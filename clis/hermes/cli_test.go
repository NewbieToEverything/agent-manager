package hermes

import (
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/status"
)

func TestMain(m *testing.M) { clitest.Main(m, fakes) }

func engine(t *testing.T) *status.Engine {
	t.Helper()
	return clitest.Engine(t, "hermes", CLI)
}

// Hermes fixtures follow the classic prompt_toolkit interface in Hermes Agent
// v0.20.0. Agent Manager launches --cli explicitly so user TUI preferences do
// not change these status surfaces underneath the detector.
func TestHermesPanes(t *testing.T) {
	engine := engine(t)
	cases := []struct {
		name string
		pane string
		want string
	}{
		{"idle at prompt",
			"Welcome to Hermes Agent\n  ⚕ hermes-4 │ ctx -- │ ⏲ 0s\n────────────────────────\n❯ ", status.Idle},
		{"profile-prefixed prompt",
			"  ⚕ hermes-4 │ ctx -- │ ⏲ 0s\n────────────────────────\ncoder ❯ ", status.Idle},
		{"active turn",
			"  ◇ cogitating...  (  4.2s)\n  ⚕ hermes-4 │ ctx -- │ ⏱ 4s\n────────────────────────\n⚕ ❯ msg=interrupt · /queue · /bg · /steer · Ctrl+C cancel", status.Working},
		{"approval dialog",
			"╭────────────────────────╮\n│ Run rm build.tmp?      │\n│ Allow once             │\n│ Deny                   │\n╰────────────────────────╯\n  ↑/↓ to select, Enter to confirm  (299s)\n⚠ ❯ ", status.Waiting},
		{"clarify free text",
			"╭────────────────────────╮\n│ Which target?          │\n╰────────────────────────╯\n  type your answer and press Enter\n✎ ❯ ", status.Waiting},
		{"first-run setup",
			"It looks like Hermes isn't configured yet -- no API keys or providers found.\nRun setup now? [Y/n] ", status.Waiting},
		{"first-run provider setup",
			"⚕ No inference provider is configured yet — let's fix that.\n  Set up a provider now? [Y/n]: ", status.Waiting},
		{"background work",
			"Started a background delegation.\n  ⚕ hermes-4 │ ctx -- │ ⛓ 2 │ ⏲ 8s\n────────────────────────\n❯ ", status.Working},
		{"rate limited",
			"❌ Rate limited after 3 retries — too many requests\n  ⚕ hermes-4 │ ctx -- │ ⏲ 0s\n────────────────────────\n❯ ", status.Errored},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, _ := engine.Match("hermes", tc.pane); got != tc.want {
				t.Fatalf("Match() = %q want %q", got, tc.want)
			}
		})
	}

	if got := engine.TurnEndedState("hermes", "╭────╮\n│ All done. │\n╰────╯\n  ⚕ hermes-4 │ ctx -- │ ⏲ 4s\n────────"); got != status.Finished {
		t.Fatalf("completed turn = %q want finished", got)
	}
	if got := engine.TurnEndedState("hermes", "╭────╮\n│ Which target? │\n╰────╯\n  ⚕ hermes-4 │ ctx -- │ ⏲ 4s\n────────"); got != status.Waiting {
		t.Fatalf("question turn = %q want waiting", got)
	}
}

// Rows captured from Hermes Agent: a line break leaves the caret on a blank composer row.
func TestComposerHoldsADraftThatEndsInALineBreak(t *testing.T) {
	engine := engine(t)
	rule := strings.Repeat("─", 80)
	cases := []struct {
		name   string
		rows   []string
		caretY int
		want   bool
	}{
		{"hermes wrapped draft", []string{
			rule,
			"❯ Run this exact shell command once, replacing <name> with a short 2-4 word keba",
			"en continue.",
			"",
			rule,
		}, 3, true},
		{"hermes collapsed paste", []string{
			rule,
			"❯ [Pasted text #1: 9 lines → /tmp/home/.hermes/pastes/paste_1_224143.txt]",
			"",
			rule,
		}, 2, true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := status.ComposerHoldsDraft(engine, "hermes", strings.Join(test.rows, "\n"), test.caretY); got != test.want {
				t.Fatalf("composer holds a draft = %v, want %v", got, test.want)
			}
		})
	}
}

// The composer rows are the ones Hermes Agent was captured drawing.
func TestComposerTellsADraftFromTheHint(t *testing.T) {
	engine := engine(t)
	const italic, reset = "\x1b[3m", "\x1b[0m"
	rule := strings.Repeat("─", 40)
	cases := []struct {
		name   string
		styled []string
		caretY int
		want   bool
	}{
		{"hermes italic hint", []string{rule, "❯ \x1b[38;2;85;85;85m" + italic + "Find and fix a failing test" + reset, rule}, 1, false},
		{"hermes draft", []string{rule, "❯ fix the login bug", rule}, 1, true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := status.ComposerHoldsDraft(engine, "hermes", strings.Join(test.styled, "\n"), test.caretY); got != test.want {
				t.Fatalf("composer holds a draft = %v, want %v", got, test.want)
			}
		})
	}
}

func TestFullTurnTextBounds(t *testing.T) {
	engine := engine(t)
	cases := []struct {
		name, pane, want string
	}{
		{
			name: "hermes stops at the newest prompt it drew",
			pane: "────────────────\n" +
				"● first prompt\n" +
				"────────────────\n" +
				"╭─ ⚕ Hermes ─────╮\n" +
				"first answer\n" +
				"╰────────────────╯\n" +
				"────────────────\n" +
				"● second prompt\n" +
				"Initializing agent...\n" +
				"────────────────\n" +
				"┌─ Reasoning ────┐\n" +
				"thinking about it\n" +
				"└────────────────┘\n" +
				"╭─ ⚕ Hermes ─────╮\n" +
				"second answer\n" +
				"╰────────────────╯\n" +
				" ⚕ grok-4.6 │ 22.2K/500K │ 23s\n" +
				"────────────────\n" +
				"❯ ",
			want: "thinking about it\nsecond answer",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text, _, ok := engine.FullTurnText("hermes", tc.pane)
			if !ok {
				t.Fatal("ok should be true")
			}
			if text != tc.want {
				t.Fatalf("FullTurnText =\n%q\nwant\n%q", text, tc.want)
			}
		})
	}
}
