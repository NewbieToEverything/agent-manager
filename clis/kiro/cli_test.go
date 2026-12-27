package kiro

import (
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/status"
)

func TestMain(m *testing.M) { clitest.Main(m, nil) }

func engine(t *testing.T) *status.Engine {
	t.Helper()
	return clitest.Engine(t, "kiro", CLI)
}

func kiroFrame(t *testing.T, name string) string {
	t.Helper()
	return clitest.Pane(t, "3.1.0/"+name+".txt")
}

// A closed turn rests on the default. The poller turns a working turn that
// goes quiet into finished.
func TestKiroPanes(t *testing.T) {
	engine := engine(t)
	for _, tc := range []struct{ frame, want string }{
		{"startup", status.Waiting},
		{"positional-trust", status.Waiting},
		{"idle", status.Idle},
		{"idle-narrow", status.Idle},
		{"draft", status.Idle},
		{"working", status.Working},
		{"working-thinking", status.Working},
		{"approval", status.Waiting},
		{"picker", status.Waiting},
		{"resume-picker", status.Waiting},
		{"finished", status.Idle},
		{"positional-done", status.Idle},
		{"resumed", status.Idle},
	} {
		t.Run(tc.frame, func(t *testing.T) {
			if got, _ := engine.Match("kiro", kiroFrame(t, tc.frame)); got != tc.want {
				t.Fatalf("Match(%s) = %q want %q", tc.frame, got, tc.want)
			}
		})
	}
}

func TestKiroDialogsHoldTyping(t *testing.T) {
	engine := engine(t)
	for frame, want := range map[string]string{"startup": status.Waiting, "approval": status.Waiting, "picker": status.Waiting, "resume-picker": status.Waiting, "working": status.Working, "idle": "", "finished": ""} {
		if got := engine.TypingHold("kiro", kiroFrame(t, frame)); got != want {
			t.Fatalf("TypingHold(%s) = %q want %q", frame, got, want)
		}
	}
}

func TestKiroComposer(t *testing.T) {
	engine := engine(t)
	for _, frame := range []string{"idle", "finished", "working"} {
		if draft, ok := engine.InputDraft("kiro", kiroFrame(t, frame)); ok || draft != "" {
			t.Fatalf("%s draft = %q %v", frame, draft, ok)
		}
	}
	if draft, ok := engine.InputDraft("kiro", kiroFrame(t, "draft")); !ok || draft != "draft text not sent" {
		t.Fatalf("draft = %q %v", draft, ok)
	}
	if echoed, ok := engine.LastUserEcho("kiro", kiroFrame(t, "finished")); !ok || echoed != "Run the shell command: ls" {
		t.Fatalf("echo = %q %v", echoed, ok)
	}
	if got, _, ok := engine.LastMessage("kiro", kiroFrame(t, "positional-done")); !ok || got != "ok" {
		t.Fatalf("LastMessage = %q %v", got, ok)
	}
}

func TestKiroClosedTurnEndsOnItsReply(t *testing.T) {
	engine := engine(t)
	finished := kiroFrame(t, "finished")
	region, ok := engine.ActivityRegion("kiro", finished)
	if !ok {
		t.Fatal("no activity region at the idle composer")
	}
	if got := engine.TurnEndedState("kiro", region); got != status.Finished {
		t.Fatalf("TurnEndedState = %q want finished", got)
	}
	asked := strings.Replace(region, "• README.md\n", "• Want me to open README.md?\n", 1)
	if got := engine.TurnEndedState("kiro", asked); got != status.Waiting {
		t.Fatalf("TurnEndedState after a question = %q want waiting", got)
	}
	// The status bar's context gauge moves between turns. It is chrome, so it
	// never reads as streaming output.
	moved := strings.Replace(region, "◔ 2%", "◔ 9%", 1)
	if engine.RegionContent("kiro", moved) != engine.RegionContent("kiro", region) {
		t.Fatal("a moved context gauge changed the region content")
	}
}

func TestKiroQuotedDialogsAndBusyRowStayIdle(t *testing.T) {
	engine := engine(t)
	finished := kiroFrame(t, "finished")
	for _, quote := range []string{
		" Trust this workspace?\n ❯ Trust, continue\n esc to exit · ↑↓ to navigate · ↵ to select",
		" Run ls requires approval\n ❯ Allow once\n esc to close · ↑↓ to navigate · ↵ to select · Tab to edit",
		"›  Kiro is working · 3s · Type to steer · Ctrl+S to queue",
		" ↑↓ to navigate · ↵ to select · ctrl+p to preview · + to view all controls",
	} {
		pane := strings.Replace(finished, "• README.md\n", quote+"\n", 1)
		if got, _ := engine.Match("kiro", pane); got != status.Idle {
			t.Fatalf("quote %q = %q want idle", quote, got)
		}
	}
}

func TestKiroQuotedPickersStayFinished(t *testing.T) {
	engine := engine(t)
	for _, frame := range []string{"picker", "resume-picker"} {
		t.Run(frame, func(t *testing.T) {
			quote := "• Here is a quoted picker:\n" + kiroFrame(t, frame)
			pane := strings.Replace(kiroFrame(t, "finished"), "• README.md\n", quote, 1)
			if got, _ := engine.Match("kiro", pane); got != status.Idle {
				t.Fatalf("quoted picker = %q want idle", got)
			}
			if got := engine.TypingHold("kiro", pane); got != "" {
				t.Fatalf("quoted picker typing hold = %q want none", got)
			}
			region, ok := engine.ActivityRegion("kiro", pane)
			if !ok || engine.TurnEndedState("kiro", region) != status.Finished {
				t.Fatal("quoted picker did not settle finished")
			}
		})
	}
}

// The composer rows are the ones Kiro CLI was captured drawing.
func TestComposerTellsADraftFromTheHint(t *testing.T) {
	engine := engine(t)
	rule := strings.Repeat("─", 40)
	cases := []struct {
		name   string
		styled []string
		caretY int
		want   bool
	}{
		{"kiro hint words", []string{rule, "›  ask a question or describe a task ↵"}, 1, false},
		{"kiro hint in other words, drawn in color 8 of 256", []string{rule, "›  \x1b[38;5;8mrunning shell command · ctrl+c to cancel\x1b[39m"}, 1, false},
		{"kiro draft", []string{rule, "› draft text not sent"}, 1, true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := status.ComposerHoldsDraft(engine, "kiro", strings.Join(test.styled, "\n"), test.caretY); got != test.want {
				t.Fatalf("composer holds a draft = %v, want %v", got, test.want)
			}
		})
	}
}

// The panes captured without the composer's pens: the caret sits on the
// composer's marker row.
func TestComposerReadsTheCapturedPanes(t *testing.T) {
	engine := engine(t)
	cases := []struct {
		frame string
		want  bool
	}{
		{"3.1.0/idle.txt", false},
		{"3.1.0/finished.txt", false},
		{"3.1.0/draft.txt", true},
	}
	for _, test := range cases {
		t.Run(test.frame, func(t *testing.T) {
			if got := clitest.ComposerHoldsDraft(t, engine, "kiro", clitest.Pane(t, test.frame), false); got != test.want {
				t.Fatalf("composer holds a draft = %v, want %v", got, test.want)
			}
		})
	}
}
