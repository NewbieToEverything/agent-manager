package pi

import (
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/status"
)

func TestMain(m *testing.M) { clitest.Main(m, fakes) }

func engine(t *testing.T) *status.Engine {
	t.Helper()
	return clitest.Engine(t, "pi", CLI)
}

// Pi 0.83.0 fixtures cover its resting editor, active spinner, project-trust
// selector, and final question or error directly above the editor.
func TestPiPanes(t *testing.T) {
	engine := engine(t)
	editor := "\n\n──────────────────────────────\n\n──────────────────────────────\n~/dev/project (main)\nanthropic/claude-sonnet-4"
	trust := "──────────────────────────────\n\nProject trust\n~/dev/project\n\nSaved decision: none\nCurrent session: untrusted\n\n→ Trust this project\n  Keep it untrusted\n\n↑↓ navigate  enter save  esc cancel\n\n──────────────────────────────"
	cases := []struct {
		name string
		pane string
		want string
	}{
		{"resting turn", "Implementation complete." + editor, status.Finished},
		{"resumed session", "Resumed session" + editor, status.Idle},
		{"resumed session with trailing blanks", "Resumed session" + editor + "\n\n", status.Idle},
		{"historical resumed frame", "Resumed session" + editor + "\n\nImplementation complete." + editor, status.Finished},
		{"active turn", "⠋ Working on the request" + editor, status.Working},
		{"active turn with trailing blanks", "⠋ Working on the request" + editor + "\n\n", status.Working},
		{"shell command", "⠙ Running command" + editor, status.Working},
		{"project trust", trust, status.Waiting},
		{"historical project trust", "Project trust\n\nTrust accepted.\n\nImplementation complete." + editor, status.Finished},
		{"historical spinner", "⠋ Working on the request\n\nImplementation complete." + editor, status.Finished},
		{"historical spinner frame", "⠋ Working on the request" + editor + "\n\nImplementation complete." + editor, status.Finished},
		{"final question", "Which option do you prefer?" + editor, status.Waiting},
		{"question with trailing blanks", "Which option do you prefer?" + editor + "\n\n", status.Waiting},
		{"old question", "Which option do you prefer?\n\nI used option A." + editor, status.Finished},
		{"historical question frame", "Which option do you prefer?" + editor + "\n\nImplementation complete." + editor, status.Finished},
		{"current error", "Error: request failed" + editor, status.Errored},
		{"rate limit reached", "Hugging Face rate limit reached" + editor, status.Errored},
		{"question-mark error", "Error: request failed?" + editor, status.Errored},
		{"error with trailing blanks", "Error: request failed" + editor + "\n\n", status.Errored},
		{"old error", "Error: first attempt failed\n\nRetry completed." + editor, status.Finished},
		{"historical error frame", "Error: request failed" + editor + "\n\nImplementation complete." + editor, status.Finished},
		{"active turn behind a 3-line extension footer",
			" ⠴ Working...\n\n─────────────────────────────────\n \n─────────────────────────────────\n~/scratch/2026-08-26-agent-man...\n↑12 ↓7.7k R77k W16k CH99.2% $0...\nhydra:navigator hit 89.0% (las...", status.Working},
		{"active turn behind a 2-line footer stays covered",
			" ⠴ Working...\n\n─────────────────────────────────\n \n─────────────────────────────────\n~/scratch/2026-08-26-agent-man...\n↑12 ↓7.7k R77k W16k CH99.2% $0...", status.Working},
		{"active turn behind a 5-line extension footer",
			" ⠴ Working...\n\n─────────────────────────────────\n \n─────────────────────────────────\n~/scratch/2026-08-26-agent-man...\n↑12 ↓7.7k R77k W16k CH99.2% $0...\nhydra:navigator hit 89.0% (las...\nmodel anthropic/claude-sonnet-4\ncontext 41.2k of 200k used", status.Working},
		{"active turn behind a 6-line extension footer falls to the default",
			" ⠴ Working...\n\n─────────────────────────────────\n \n─────────────────────────────────\n~/scratch/2026-08-26-agent-man...\n↑12 ↓7.7k R77k W16k CH99.2% $0...\nhydra:navigator hit 89.0% (las...\nmodel anthropic/claude-sonnet-4\ncontext 41.2k of 200k used\nbranch fix/pi-footer-lines", status.Finished},
		{"resting turn behind a 3-line extension footer",
			"Implementation complete." + editor + "\nhydra:navigator hit 89.0% (last hour)", status.Finished},
		{"active turn with the spinner in the composer border",
			"── ⠹ Working ─────────────────────────────────────\n\n──────────────────────────────────────────────────\n~\n↑116 ↓26k R1.4M W61k CH96.6% $2.862 (sub) 6.2%/1.\nhydra:navigator+simplifier hit 97.1% (last 98.8%)", status.Working},
		{"active turn with a draft typed into the composer",
			"── ⠹ Working ─────────────────────────────────────\nfollow-up I am typing\n──────────────────────────────────────────────────\n~\n↑116 ↓26k R1.4M W61k CH96.6% $2.862 (sub) 6.2%/1.\nhydra:navigator+simplifier hit 97.1% (last 98.8%)", status.Working},
		{"active turn with a multiline draft in the composer",
			"── ⠹ Working ─────────────────────────────────────\nfollow-up I am typing\n\nsecond paragraph\n──────────────────────────────────────────────────\n~/dev/project (main)\n0.1%/128k (auto) slow", status.Working},
		{"active turn with a draft under a standalone spinner",
			" ⠴ Working...\n\n─────────────────────────────────\nfollow-up I am typing\n─────────────────────────────────\n~/scratch/2026-08-26-agent-man...\n↑12 ↓7.7k R77k W16k CH99.2% $0...", status.Working},
		{"historical border spinner frame",
			"── ⠹ Working ─────────────────────────────────────\n\n──────────────────────────────\n~/dev/project (main)\nanthropic/claude-sonnet-4\n\nImplementation complete." + editor, status.Finished},
		{"historical border spinner with a draft in the resting composer",
			"── ⠹ Working ─────────────────────────────────────\nold draft\n──────────────────────────────\n~/dev/project (main)\nanthropic/claude-sonnet-4\n\nImplementation complete.\n\n──────────────────────────────\nnew draft\n──────────────────────────────\n~/dev/project (main)\nanthropic/claude-sonnet-4", status.Finished},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, _ := engine.Match("pi", tc.pane); got != tc.want {
				t.Fatalf("Match(%s) = %q want %q", tc.name, got, tc.want)
			}
		})
	}
}

// The composer rows are the ones Pi was captured drawing.
func TestComposerTellsADraftFromTheHint(t *testing.T) {
	engine := engine(t)
	const faint, inverse, reset = "\x1b[2m", "\x1b[7m", "\x1b[0m"
	rule := strings.Repeat("─", 40)
	cases := []struct {
		name   string
		styled []string
		caretY int
		want   bool
	}{
		{"pi blank row under its rule", []string{faint + rule + reset, inverse + " " + reset, faint + rule}, 1, false},
		{"pi one-letter draft under the painted caret", []string{faint + rule + reset, inverse + "f" + reset, faint + rule}, 1, true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := status.ComposerHoldsDraft(engine, "pi", strings.Join(test.styled, "\n"), test.caretY); got != test.want {
				t.Fatalf("composer holds a draft = %v, want %v", got, test.want)
			}
		})
	}
}

func TestFullTurnTextReportsAnUnboundedCopy(t *testing.T) {
	// pi opens its region at the pane origin, so the copy falls back to
	// the pane above the composer rather than reporting nothing.
	pane := "  a pi reply row\n────────────\n\n────────────\n/tmp (main)\n"
	text, isBounded, ok := engine(t).FullTurnText("pi", pane)
	if !ok {
		t.Fatal("pi should copy the pane its region leaves empty")
	}
	if isBounded {
		t.Fatal("a pane read without a turn boundary is not bounded")
	}
	if text != "  a pi reply row" {
		t.Fatalf("pi copy = %q, want the reply row above the composer", text)
	}
}
