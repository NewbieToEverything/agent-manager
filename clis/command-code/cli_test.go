package commandcode

import (
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/status"
)

func TestMain(m *testing.M) { clitest.Main(m, nil) }

func engine(t *testing.T) *status.Engine {
	t.Helper()
	return clitest.Engine(t, "command-code", CLI)
}

// Command Code v1.32.1 fixtures are captures of the real TUI: the resting
// composer, the trust dialog, a live streamed turn (wide and narrow), the
// finished turn, the ⚠ error banner, and the insufficient-credits banner.
// The composer stays visible during a turn, with the busy footer sitting
// above it.
func TestCommandCodePanes(t *testing.T) {
	engine := engine(t)
	border := "────────────────────────────────────────────────────────────────────────────────────"
	footer := border + "\n❯ Ask your question...\n" + border + "\n  ? for shortcuts · taste on"
	header := "# Command Code v1.32.1\n# models: deepseek-v4-flash-(latest) with max effort · taste-1\n# /tmp/amcmd-proj\n"
	streaming := "⠶ Paragraph 0 adds a little more of the streaming story so the reply keeps growing past the viewport.\n\n ◇ Ready...  esc to interrupt • 4s • ↓ 0\n"
	cases := []struct {
		name string
		pane string
		want string
	}{
		{"resting composer", header + footer, status.Idle},
		{"trust dialog", "Do you trust the files in this folder?\n/tmp/amcmd-proj2\n\nCommand Code may read files in this folder. Reading untrusted files may lead Command Code to behave in unexpected ways.\n\nWith your permission Command Code may execute files in this folder. Executing untrusted code is unsafe.\n\n❯ 1. Yes, proceed\n  2. No, exit\n\n↑/↓ to navigate · enter to select · esc to exit", status.Waiting},
		{"approval dialog", "Execute Shell Command\nCommand Code needs to execute echo \"hi\" > hello.txt.\n❯ 1. Yes\n  2. Yes, don't ask again for this exact command in this project\n  3. No, tell Command Code what to do differently\n\n↑/↓ navigate · enter select", status.Waiting},
		{"streaming turn", header + streaming + footer, status.Working},
		{"streaming turn narrow", "⠶ Paragraph 0 adds a little more of the streaming story\n   so the reply keeps growing past the viewport.\n\n ◇ Ready...  0\n" + footer, status.Working},
		{"streaming footer with long duration and tokens", header + "⠶ Paragraph 0 adds a little more of the streaming story so the reply keeps growing past the viewport.\n\n ○ Channeling…  esc to interrupt • 116m 57s • ↓ 41.1k\n" + footer, status.Working},
		{"streaming footer with permission note", header + "⠶ Paragraph 0 adds a little more of the streaming story so the reply keeps growing past the viewport.\n\n ⌘ Shell command allowed  esc to interrupt • 35m 8s • ↓ 22.0k\n" + footer, status.Working},
		{"streaming footer, tick counter only", header + "⠶ Paragraph 0 adds a little more of the streaming story so the reply keeps growing past the viewport.\n\n ○ Channeling…  116m 57s\n" + footer, status.Working},
		{"finished turn", header + "⠶ Paragraph 0 adds a little more of the streaming story so the reply keeps growing past the viewport.\n\n  Paragraph 1 adds a little more of the streaming story so the reply keeps growing past the viewport.\n\n ✻ Worked for 3s\n" + footer, status.Finished},
		{"thought-for turn end with expand hint", header + "⠶ Paragraph 0 adds a little more of the streaming story so the reply keeps growing past the viewport.\n\n✻ Thought for 2 seconds [ctrl+o to expand]\n" + footer, status.Finished},
		{"thought-for turn end, plural second", header + "❯ hi\n✻ Thought for 1 second [ctrl+o to expand]\n⠶ Sure.\n✻ Thought for 7 seconds [ctrl+o to expand]\n" + footer, status.Finished},
		{"thought-for end above a trailing recap", header + "❯ hi\n✻ Thought for 1 second [ctrl+o to expand]\n⠶ Sure.\n✻ Thought for 7 seconds [ctrl+o to expand]\n\nTASTE  Learned\n└ Keep the composer clean.\n" + footer, status.Finished},
		// the » hint row is chrome, so a turn-end marker above it still
		// reads as the newest summary rather than hiding behind the hint
		{"accept-edits hint under a thought-for end", header + "❯ hi\n✻ Thought for 2 seconds [ctrl+o to expand]\n» accept edits on [shift+tab]\n" + footer, status.Finished},
		{"fast turn with no worked line", "⠶ Sure, which file should I edit?\n" + footer, status.Idle},
		{"resumed conversation", "❯ hi\n✻ Thought for 1 second [ctrl+o to expand]\n⠶ Hey! What are we working on today? I can dig into code, build something, debug issues, or explore the repo.\n" + footer, status.Idle},
		{"current error", "⚠ Error: request failed\n" + footer, status.Errored},
		{"failed shell command", "❯ run this shell command and report its output: sh -c \"exit 1\"\n✻ Thought for 1 second [ctrl+o to expand]\n SHELL  [sh -c \"exit 1\"]\n └ Exit code: 1\n✻ Thought for 1 second [ctrl+o to expand]\n⠶ The command exited with code 1, as expected. No stdout or stderr output was produced.\n ✻ Worked for 2s\n" + footer, status.Finished},
		{"insufficient credits", "⚠ You have insufficient credits to make this request. Please purchase more credits to continue using Command Code here: https://example.com\n" + footer, status.Errored},
		{"question turn", "❯ hi\nWhich file should I edit, A or B?\n ✻ Worked for 3s\n" + footer, status.Waiting},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, _ := engine.Match("command-code", tc.pane); got != tc.want {
				t.Fatalf("Match(%s) = %q want %q", tc.name, got, tc.want)
			}
		})
	}
}

// Command Code shapes, verified accountless on v1.32.1 with the inject
// stream: replies open on a static ⠶ row, prompts echo on ❯ like claude,
// and the composer paints "Ask your question..." on its empty row.
func TestCommandCodeRowShapes(t *testing.T) {
	engine := engine(t)
	pane := "# Command Code v1.32.1\n" +
		"❯ Reply with exactly: CMD ECHO TEST DONE.\n" +
		"⠶ CMD ECHO TEST DONE.\n" +
		"  And a second line of the reply.\n" +
		"────────────────────────\n" +
		"❯ Ask your question...\n" +
		"────────────────────────\n" +
		"  ? for shortcuts · taste on"
	if echoed, ok := engine.LastUserEcho("command-code", pane); !ok || echoed != "Reply with exactly: CMD ECHO TEST DONE." {
		t.Fatalf("command-code echo = %q ok=%v", echoed, ok)
	}
	line, anchored, ok := engine.LastMessage("command-code", pane)
	if !ok || !anchored || line != "CMD ECHO TEST DONE. And a second line of the reply." {
		t.Fatalf("command-code reply = %q anchored=%v ok=%v", line, anchored, ok)
	}
	if _, ok := engine.InputDraft("command-code", "⠶ Done.\n❯ Ask your question..."); ok {
		t.Fatal("the composer placeholder should not read as a draft")
	}
}

// The composer rows are the ones Command Code was captured drawing, its caret
// parked below them.
func TestComposerTellsADraftFromTheHint(t *testing.T) {
	engine := engine(t)
	rule := strings.Repeat("─", 40)
	cases := []struct {
		name   string
		styled []string
		caretY int
		want   bool
	}{
		{"command-code draft opening on the hint's words", []string{rule, "❯ Ask your question about this repository", rule}, 1, true},
		{"command-code draft, caret parked below", []string{rule, "❯ fix the login bug", rule, "  ? for shortcuts", "", ""}, 5, true},
		{"caret below the captured rows of a parked draft", []string{"❯ fix the login bug", "", "  ? for shortcuts"}, 6, true},
		{"command-code caret parked under its footer", []string{rule + rule, "❯ Ask your question...", rule + rule, "  ? for shortcuts · taste on", "", ""}, 5, false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := status.ComposerHoldsDraft(engine, "command-code", strings.Join(test.styled, "\n"), test.caretY); got != test.want {
				t.Fatalf("composer holds a draft = %v, want %v", got, test.want)
			}
		})
	}
}

// command-code's approval dialog draws its selected option on the
// composer row, so the question sits at the end of the region above it.
// Frame from a live Command Code v1.79.2 session on 2026-10-11.
func TestLastMessageQuotesACommandCodeApproval(t *testing.T) {
	engine := engine(t)
	pane := "⠶ total 0\n" +
		"    drwxr-xr-x@  3 yoan  wheel   96 Oct 11 00:05 .\n" +
		"  The /tmp/amnb2/work directory exists and contains a single .commandcode\n" +
		"  subdirectory.\n" +
		"\n" +
		"❯ Use your file write tool to create probe.txt in the current directory\n" +
		"  containing the word hi. Use no other tool.\n" +
		"\n" +
		"────────────\n" +
		"Create File\n" +
		"\n" +
		"Do you want to create probe.txt?\n" +
		"\n" +
		"❯ 1. Yes\n" +
		"  2. Yes, allow all edits this session [shift+tab]\n" +
		"  3. No, tell Command Code what to do differently\n" +
		"\n" +
		"↑/↓ navigate · enter select · Run cmd --yolo to bypass all permissions (Docs ↗)\n"
	quote, anchored, ok := engine.LastMessage("command-code", pane)
	if !ok || !anchored || quote != "Do you want to create probe.txt?" {
		t.Fatalf("quote = %q anchored=%v ok=%v, want the approval question", quote, anchored, ok)
	}
	if state, _ := engine.Match("command-code", pane); state != status.Waiting {
		t.Fatalf("state = %q, want waiting", state)
	}
}

func TestFullTurnTextBounds(t *testing.T) {
	engine := engine(t)
	cases := []struct {
		name, pane, want string
	}{
		{
			name: "command-code keeps both rows of the reply",
			pane: "❯ Reply with exactly: CMD ECHO TEST DONE.\n" +
				"⠶ CMD ECHO TEST DONE.\n" +
				"  And a second line of the reply.\n" +
				"❯ Ask your question...",
			want: "⠶ CMD ECHO TEST DONE.\n  And a second line of the reply.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text, _, ok := engine.FullTurnText("command-code", tc.pane)
			if !ok {
				t.Fatal("ok should be true")
			}
			if text != tc.want {
				t.Fatalf("FullTurnText =\n%q\nwant\n%q", text, tc.want)
			}
		})
	}
}

func TestFullTurnTextPendingWrappedPrompt(t *testing.T) {
	engine := engine(t)
	pending := "❯ new question that wraps\n  continuation of the new question\n❯ "
	for _, answered := range []bool{false, true} {
		pane, want := pending, ""
		if answered {
			pane = "❯ original question\n⠶ Previous answer.\n\n" + pending
			want = "⠶ Previous answer."
		}
		if got, _, ok := engine.FullTurnText("command-code", pane); !ok || got != want {
			t.Fatalf("answered=%v: copied %q, ok=%v; want %q", answered, got, ok, want)
		}
	}
}

func TestPlainPaneLeavesOutTheComposerHint(t *testing.T) {
	engine := engine(t)
	rule := strings.Repeat("─", 40)
	clitest.WantPlainPane(t, engine, "command-code", "command-code draft opening on the hint's words", []string{rule, "❯ Ask your question about this repository", rule}, 1, []string{rule, "❯ Ask your question about this repository", rule})
	clitest.WantPlainPane(t, engine, "command-code", "command-code hint, caret parked below", []string{rule, "❯ Ask your question...", rule, "  ? for shortcuts", "", ""}, 5, []string{rule, "❯", rule, "  ? for shortcuts", "", ""})
}
