package muse

import (
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/status"
)

func TestMain(m *testing.M) { clitest.Main(m, fakes) }

func engine(t *testing.T) *status.Engine {
	t.Helper()
	return clitest.Engine(t, "muse", CLI)
}

// Muse 1.3.0 pane shapes captured with the offline echo provider.
func TestMuseStatus(t *testing.T) {
	engine := engine(t)
	composer := "── Voice input (⌥ + v to start) ────────────\n❯\n────────────────\n  echo · /work · Auto-review\n"
	for _, tc := range []struct{ name, pane, want string }{
		{"idle", "Muse Code\n" + composer, status.Idle},
		{"trust", "Do you trust this workspace?\n> 1  Trust and continue\n  2  Quit", status.Waiting},
		{"working", "❯ hello\n◇ Thinking (12s · esc to interrupt)\n" + composer, status.Working},
		{"thinking", "◆ Thinking (1m 2s · esc to interrupt)\n" + composer, status.Working},
		{"quoted hint", "◆ The shortcut is esc to interrupt.\n" + composer, status.Idle},
		{"picker", "  Resume a previous session\n❯ just now    blush-polaris · hello\n  1 / 3 · 34%  enter resume  esc exit", status.Waiting},
		{"empty picker", "  Resume a previous session\n  No sessions for this workspace.\n  0 / 0 · 0%  enter resume  esc exit", status.Waiting},
		{"draft", "❯ check this output\n  error: boom happened\n  > 1  pick me\n  done\n────────────────\n", status.Idle},
		{"quoted error", "❯ explain this\n◆ error: boom happened\n" + composer, status.Idle},
		{"missing session", "retained session not found: session 00000000-0000-4000-8000-000000000001 has no saved log\n\n", status.Errored},
		{"quoted missing session", "❯ explain this\n◆ retained session not found: session missing has no saved log\n" + composer, status.Idle},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, _ := engine.Match("muse", tc.pane); got != tc.want {
				t.Fatalf("Match = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestMusePromptAndReply(t *testing.T) {
	engine := engine(t)
	for _, divider := range []string{"────────────────", "── Voice input (⌥ + v to start) ────────────"} {
		pane := "❯ earlier prompt\n◆ earlier reply\n❯ hello muse\n\n◆ echo: hello muse\n\n" + divider + "\n❯\n────────────────\n  echo · /work · Auto-review\n"
		if _, ok := engine.ActivityRegion("muse", pane); !ok {
			t.Fatal("composer did not bound the activity region")
		}
		if got := engine.TypingHold("muse", pane); got != "" {
			t.Fatalf("resting prompt held as %q", got)
		}
		if got, ok := engine.LastUserEcho("muse", pane); !ok || got != "hello muse" {
			t.Fatalf("LastUserEcho = %q, %v", got, ok)
		}
		if got, anchored, ok := engine.LastMessage("muse", pane); !ok || !anchored || got != "echo: hello muse" {
			t.Fatalf("LastMessage = %q, %v, %v", got, anchored, ok)
		}
		if got, bounded, ok := engine.FullTurnText("muse", pane); !ok || !bounded || got != "◆ echo: hello muse" {
			t.Fatalf("FullTurnText = %q, %v, %v", got, bounded, ok)
		}
	}
	picker := "  Resume a previous session\n❯ just now    blush-polaris · hello\n  1 / 3 · 34%  enter resume  esc exit"
	if got := engine.TypingHold("muse", picker); got != status.Waiting {
		t.Fatalf("picker TypingHold = %q", got)
	}
}

// Rows captured from Muse Code: a line break leaves the caret on a blank composer row.
func TestComposerHoldsADraftThatEndsInALineBreak(t *testing.T) {
	engine := engine(t)
	rule := strings.Repeat("─", 80)
	voice := "── Voice input (alt(option)+v to start) " + strings.Repeat("─", 40)
	cases := []struct {
		name   string
		rows   []string
		caretY int
		want   bool
	}{
		{"muse draft under its marker row", []string{voice, "❯", "  hello world", rule}, 2, true},
		{"muse empty composer under its marker row", []string{voice, "❯", "  ", rule}, 2, false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := status.ComposerHoldsDraft(engine, "muse", strings.Join(test.rows, "\n"), test.caretY); got != test.want {
				t.Fatalf("composer holds a draft = %v, want %v", got, test.want)
			}
		})
	}
}

func TestAwaitsReply(t *testing.T) {
	engine := engine(t)
	for _, test := range []struct {
		name, pane string
		want       bool
	}{
		{"splash above an unanswered prompt", "Muse Code\n❯ fix the bug\n❯ ", true},
		{"earlier reply above an unanswered prompt", "❯ hi\n◆ hello\n❯ fix the bug\n❯ ", true},
		{"answered prompt", "❯ fix the bug\n◆ done\n❯ ", false},
	} {
		if got := engine.AwaitsReply("muse", test.pane); got != test.want {
			t.Errorf("%s: AwaitsReply = %v, want %v", test.name, got, test.want)
		}
	}
}
