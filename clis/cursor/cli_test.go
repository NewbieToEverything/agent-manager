package cursor

import (
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/status"
)

func TestMain(m *testing.M) { clitest.Main(m, fakes) }

func engine(t *testing.T) *status.Engine {
	t.Helper()
	return clitest.Engine(t, "cursor", CLI)
}

func cursorFrame(t *testing.T, name string) string {
	t.Helper()
	return clitest.Pane(t, "2026.10.19-6bbf2c4/"+name+".txt")
}

func TestCursorPanes(t *testing.T) {
	engine := engine(t)
	for _, tc := range []struct{ frame, want string }{
		{"splash", status.Waiting},
		{"trust", status.Waiting},
		{"trusting", status.Working},
		{"idle", status.Idle},
		{"draft", status.Idle},
		{"working", status.Working},
		{"running", status.Working},
		{"approval", status.Waiting},
		{"resting", status.Idle},
	} {
		t.Run(tc.frame, func(t *testing.T) {
			if got, _ := engine.Match("cursor", cursorFrame(t, tc.frame)); got != tc.want {
				t.Fatalf("Match(%s) = %q want %q", tc.frame, got, tc.want)
			}
		})
	}
}

func TestCursorComposer(t *testing.T) {
	engine := engine(t)
	if draft, ok := engine.InputDraft("cursor", cursorFrame(t, "idle")); ok || draft != "" {
		t.Fatalf("idle draft = %q %v", draft, ok)
	}
	draft, ok := engine.InputDraft("cursor", cursorFrame(t, "draft"))
	if !ok || draft != "Reply with the single word pong. Do not use tools." {
		t.Fatalf("draft = %q %v", draft, ok)
	}
	if draft, ok := engine.InputDraft("cursor", cursorFrame(t, "running")); ok || draft != "" {
		t.Fatalf("running composer = %q %v", draft, ok)
	}
	got, _, ok := engine.LastMessage("cursor", cursorFrame(t, "resting"))
	if !ok || got != "Done — pong.txt now contains pong." {
		t.Fatalf("LastMessage = %q %v", got, ok)
	}
}

func TestCursorQuotedFooterStaysIdle(t *testing.T) {
	engine := engine(t)
	resting := cursorFrame(t, "resting")
	for _, quote := range []string{"ctrl+c to stop", "Run this command?", "Press any key to log in...", "Workspace Trust Required"} {
		if got, _ := engine.Match("cursor", strings.Replace(resting, "Done — pong.txt now contains pong.", quote, 1)); got != status.Idle {
			t.Fatalf("quote %q = %q want idle", quote, got)
		}
	}
}

func TestCursorQuotedTitleAtTheTailStaysIdle(t *testing.T) {
	engine := engine(t)
	resting := cursorFrame(t, "resting")
	for _, tail := range []string{"  The login screen says Press any key to log in...", "  It printed ⚠ Workspace Trust Required and then [q] Quit"} {
		if got, _ := engine.Match("cursor", resting+"\n"+tail+"\n"); got != status.Idle {
			t.Fatalf("tail %q = %q want idle", tail, got)
		}
	}
}

// The composer rows are the ones Cursor CLI was captured drawing, its caret
// parked below them.
func TestComposerTellsADraftFromTheHint(t *testing.T) {
	engine := engine(t)
	const faint, inverse, reset = "\x1b[2m", "\x1b[7m", "\x1b[0m"
	cases := []struct {
		name   string
		styled []string
		caretY int
		want   bool
	}{
		{"cursor faint hint under its painted caret, caret parked below", []string{"  → " + inverse + "A" + reset + faint + "dd a follow-up — /plan to review and build" + reset, "", "  Auto", "", ""}, 4, false},
		{"cursor draft, caret parked below", []string{"  → fix the login bug", "", "  Auto", "", ""}, 4, true},
		{"cursor caret parked under its footer", []string{"  → Plan, search, build anything", "", "  Auto", "  /tmp/w · main", "", ""}, 5, false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := status.ComposerHoldsDraft(engine, "cursor", strings.Join(test.styled, "\n"), test.caretY); got != test.want {
				t.Fatalf("composer holds a draft = %v, want %v", got, test.want)
			}
		})
	}
}

// The panes captured without the composer's pens: the caret is parked on a
// blank row below the footer.
func TestComposerReadsTheCapturedPanes(t *testing.T) {
	engine := engine(t)
	cases := []struct {
		frame string
		want  bool
	}{
		{"2026.10.19-6bbf2c4/idle.txt", false},
		{"2026.10.19-6bbf2c4/resting.txt", false},
		{"2026.10.19-6bbf2c4/draft.txt", true},
	}
	for _, test := range cases {
		t.Run(test.frame, func(t *testing.T) {
			if got := clitest.ComposerHoldsDraft(t, engine, "cursor", clitest.Pane(t, test.frame), true); got != test.want {
				t.Fatalf("composer holds a draft = %v, want %v", got, test.want)
			}
		})
	}
}

func TestAwaitsReply(t *testing.T) {
	if engine(t).AwaitsReply("cursor", "fix the bug\n→ ") {
		t.Error("tool without a message marker: AwaitsReply = true, want false")
	}
}

func TestPlainPaneLeavesOutTheComposerHint(t *testing.T) {
	engine := engine(t)
	const faint, inverse, reset = "\x1b[2m", "\x1b[7m", "\x1b[0m"
	clitest.WantPlainPane(t, engine, "cursor", "cursor hint under its painted caret, caret parked below", []string{"  → " + inverse + "A" + reset + faint + "dd a follow-up" + reset, "", "  Auto", "", ""}, 4, []string{"  →", "", "  Auto", "", ""})
}
