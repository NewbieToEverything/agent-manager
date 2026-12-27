package gemini

import (
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/status"
)

func TestMain(m *testing.M) { clitest.Main(m, fakes) }

func engine(t *testing.T) *status.Engine {
	t.Helper()
	return clitest.Engine(t, "gemini", CLI)
}

// Gemini fixtures: idle, the auth dialog, the usage-limit dialog and the
// API-error frame are captured from real gemini v0.53.0 panes (2026-07-31);
// the working spinner and tool-confirmation frames reconstruct that
// version's rendering source ("(esc to cancel, Ns)" loading suffix,
// "Waiting for user confirmation..." tip, RadioButtonSelect's "● N."
// selected row).
func TestGeminiPanes(t *testing.T) {
	engine := engine(t)
	cases := []struct {
		name string
		pane string
		want string
	}{
		{"gemini idle at prompt",
			" Gemini CLI v0.53.0\nTips for getting started:\n1. Create GEMINI.md files to customize your interactions\n──────────────────────────────\n Shift+Tab to accept edits\n▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄\n >   Type your message or @path/to/file\n▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀\n workspace (/directory)   branch   sandbox   /model\n /home/devs/proj          main     no sandbox     gemini-2.5-flash", status.Idle},
		{"gemini active turn",
			" Press Ctrl+O to show more lines of the last response\n ⠧ Thinking... (esc to cancel, 4s)                        ? for shortcuts\n──────────────────────────────\n Shift+Tab to accept edits\n▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄\n >   Type your message or @path/to/file\n▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀", status.Working},
		{"gemini tool confirmation dialog",
			"╭──────────────────────────────────────╮\n│ Edit example.txt                     │\n│ Apply this change?                   │\n│ ● 1. Allow once                      │\n│   2. Allow always                    │\n│   3. No, suggest changes (esc)       │\n╰──────────────────────────────────────╯\n⡏ Waiting for user confirmation...", status.Waiting},
		{"gemini confirmation tip without dialog rows",
			"⡏ Waiting for user confirmation...\n\n >   Type your message or @path/to/file", status.Waiting},
		{"gemini errored",
			" > Count from 1 to 5, one number per line, then stop.\n▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀\n✕ [API Error: An unknown error occurred.]\nℹ This request failed. Press F12 for diagnostics, or run /settings and change \"Error Verbosity\" to full for\n  full details.\n▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄\n >   Type your message or @path/to/file", status.Errored},
		{"gemini first-run auth dialog",
			"╭──────────────────────────────╮\n│ ? Get started                │\n│                              │\n│   How would you like to authenticate for this project?  │\n│                              │\n│   ● 1. Sign in with Google   │\n│     2. Use Gemini API Key    │\n│     3. Vertex AI             │\n│                              │\n│   (Use Enter to select)      │\n╰──────────────────────────────╯", status.Waiting},
		{"gemini usage-limit dialog",
			"╭──────────────────────────────────────╮\n│                                      │\n│ Usage limit reached for gemini-3.5-flash.  │\n│ /stats model for usage details       │\n│ /model to switch models.             │\n│                                      │\n│ ● 1. Keep trying                     │\n│   2. Stop                            │\n│                                      │\n╰──────────────────────────────────────╯", status.Errored},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, _ := engine.Match("gemini", tc.pane); got != tc.want {
				t.Fatalf("Match(%s) = %q want %q", tc.name, got, tc.want)
			}
		})
	}
}

// Gemini closes turns without a summary line, so resting status comes from
// TurnEndedState over the quiet region. The "? for shortcuts" hint and the
// approval-mode banner sit above the composer; both must count as chrome
// or the hint's "?" would read every finished turn as a question.
func TestGeminiTurnEndedState(t *testing.T) {
	engine := engine(t)
	finishedRegion := "✦ Dark screen glows with text\n  Commands flow, stories unfold\n  Prompt waits, ready now\n Press Ctrl+O to show more lines of the last response\n                    ? for shortcuts\n──────────────────────────────\n Shift+Tab to accept edits\n▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄\n"
	if got := engine.TurnEndedState("gemini", finishedRegion); got != status.Finished {
		t.Fatalf("TurnEndedState(finished region) = %q want %q", got, status.Finished)
	}
	questionRegion := "✦ Should I refactor module A or module B?\n\n                    ? for shortcuts\n Shift+Tab to accept edits\n"
	if got := engine.TurnEndedState("gemini", questionRegion); got != status.Waiting {
		t.Fatalf("TurnEndedState(question region) = %q want %q", got, status.Waiting)
	}
}

// Rows captured from Gemini CLI: a line break leaves the caret on a blank composer row.
func TestComposerHoldsADraftThatEndsInALineBreak(t *testing.T) {
	engine := engine(t)
	band, lowerBand := strings.Repeat("▄", 80), strings.Repeat("▀", 80)
	cases := []struct {
		name   string
		rows   []string
		caretY int
		want   bool
	}{
		{"gemini wrapped draft", []string{
			" Shift+Tab to accept edits                                         1 MCP server",
			band,
			" > Run this exact shell command once, replacing <name> with a short 2-4 word",
			"   kebab-case name for the broad feature or theme of this whole session (not",
			"   name from context, not a narrow step. Then continue.",
			"",
			lowerBand,
		}, 5, true},
		{"gemini draft opening on a blank line", []string{band, " > ", "   second line", "", lowerBand}, 3, true},
		{"gemini blank line inside a draft", []string{band, " > first line", "", "   third line", lowerBand}, 3, true},
		{"gemini empty composer", []string{band, " > ", "", lowerBand}, 2, false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := status.ComposerHoldsDraft(engine, "gemini", strings.Join(test.rows, "\n"), test.caretY); got != test.want {
				t.Fatalf("composer holds a draft = %v, want %v", got, test.want)
			}
		})
	}
}

// A boxed question wider than the pane joins its rows.
func TestLastMessageJoinsWrappedQuestions(t *testing.T) {
	engine := engine(t)
	t.Run("boxed gemini", func(t *testing.T) {
		pane := " > Ask me which shell I prefer.\n" +
			"▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀\n\n" +
			"╭──────────────────────────────────────────────────────────────────────╮\n" +
			"│ ? Ask User                                                           │\n" +
			"│ Which shell do you prefer for daily work on remote servers and on   │\n" +
			"│ local machines alike?                                                      │\n" +
			"│                                                                      │\n" +
			"│ ● 1. bash                                                            │\n" +
			"│   2. zsh                                                             │\n" +
			"╰──────────────────────────────────────────────────────────────────────╯"
		want := "Which shell do you prefer for daily work on remote servers and on local machines alike?"
		if line, anchored, ok := engine.LastMessage("gemini", pane); !ok || !anchored || line != want {
			t.Fatalf("wrapped boxed question = %q anchored=%v ok=%v, want %q", line, anchored, ok, want)
		}
	})
}

// Echo shapes verified live on 2026-08-23 on gemini v0.53: a > echo, a ✦ reply.
func TestLastUserEcho(t *testing.T) {
	engine := engine(t)
	pane := " > Reply with exactly: GEMINI ECHO TEST DONE.\n" +
		"▀▀▀▀▀▀▀▀▀▀▀▀\n" +
		"✦ GEMINI ECHO TEST DONE.\n" +
		"                  ? for shortcuts\n" +
		"────────────\n" +
		" Shift+Tab to accept edits\n" +
		"▄▄▄▄▄▄▄▄▄▄▄▄\n" +
		" >   Type your message or @path/to/file\n" +
		"▀▀▀▀▀▀▀▀▀▀▀▀"
	if echoed, ok := engine.LastUserEcho("gemini", pane); !ok || echoed != "Reply with exactly: GEMINI ECHO TEST DONE." {
		t.Fatalf("gemini echo = %q ok=%v", echoed, ok)
	}
	if line, anchored, ok := engine.LastMessage("gemini", pane); !ok || !anchored || line != "GEMINI ECHO TEST DONE." {
		t.Fatalf("gemini reply = %q anchored=%v ok=%v", line, anchored, ok)
	}
}

// gemini draws a message queued during a turn under the reply, with its edit
// hint, until the turn picks it up. Frames captured from gemini v0.61.0.
func TestLastMessageSkipsGeminiQueuedMessage(t *testing.T) {
	engine := engine(t)
	echo := " > Write a 600-word essay about terminal multiplexers in plain prose paragraphs. No headings, no lists, no tools.\n" +
		"▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀\n"
	reply := "✦ Terminal multiplexers let one terminal hold many sessions. A multiplexer keeps programs\n" +
		"  running after the connection drops.\n"
	queued := "  Queued (press ↑ to edit):\n" +
		"    Also, after that finishes, tell me in one plain sentence what a terminal multiplexer is, keeping\n" +
		"    it short.\n"
	footer := "\n" +
		" ⠦ Thinking... (esc to cancel, 14s)                                                       ? for shortcuts\n" +
		"────────────────────────────────────────────────────────────────────────────────────────────────────\n" +
		" Shift+Tab to accept edits                                                       1 MCP server · 1 skill\n" +
		"▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄\n" +
		" >   Type your message or @path/to/file\n" +
		"▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀\n" +
		" workspace (/directory)                          sandbox                                   /model\n" +
		" /tmp/gtest                                      no sandbox                                  Auto"
	want, _, _ := engine.LastMessage("gemini", echo+reply+footer)
	if want != "Terminal multiplexers let one terminal hold many sessions. A multiplexer keeps programs running after the connection drops." {
		t.Fatalf("quote without the queued block = %q", want)
	}
	if line, anchored, ok := engine.LastMessage("gemini", echo+reply+queued+footer); !ok || !anchored || line != want {
		t.Fatalf("queued pane quote = %q anchored=%v ok=%v, want %q as without the queued block", line, anchored, ok, want)
	}
	// before the reply starts, the queued block is all there is under the echo
	if line, _, ok := engine.LastMessage("gemini", echo+queued+footer); !ok || strings.Contains(line, "Queued") || strings.Contains(line, "Also, after") {
		t.Fatalf("queued pane with no reply yet quotes %q ok=%v", line, ok)
	}
}

// gemini's approval dialog replaces the composer, so the newest "> " row is the
// echo of the prompt that raised it and the dialog sits below. The reply line
// quotes what the dialog asks, not the previous answer. Frame captured from
// gemini v0.61.0.
func TestLastMessageQuotesGeminiApprovalQuestion(t *testing.T) {
	engine := engine(t)
	pane := " > Tea or coffee?\n" +
		"▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀\n" +
		"✦ Tea, good choice.\n" +
		"\n" +
		"▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄\n" +
		" > Run the shell command `sleep 15; echo second-done` in the foreground and wait for it to finish.\n" +
		"▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀\n" +
		"\n" +
		"╭────────────────────────────────────────────────────────────────╮\n" +
		"│ ? Shell  sleep 15; echo second-done                            │\n" +
		"│ ╭────────────────────────────────────────────────────────────╮ │\n" +
		"│ │ sleep 15; echo second-done                                 │ │\n" +
		"│ ╰────────────────────────────────────────────────────────────╯ │\n" +
		"│ Allow execution of [Shell]?                                    │\n" +
		"│                                                                │\n" +
		"│ ● 1. Allow once                                                │\n" +
		"│   2. Allow for this session                                    │\n" +
		"│   3. No, suggest changes (esc)                                 │\n" +
		"╰────────────────────────────────────────────────────────────────╯"
	if state, ok := engine.Match("gemini", pane); !ok || state != status.Waiting {
		t.Fatalf("approval pane state = %q ok=%v, want waiting", state, ok)
	}
	if line, anchored, ok := engine.LastMessage("gemini", pane); !ok || !anchored || line != "Allow execution of [Shell]?" {
		t.Fatalf("approval pane quote = %q anchored=%v ok=%v, want the dialog's question", line, anchored, ok)
	}
}

// A web_fetch dialog draws the tool's prompt above its own question; the quote
// is the question nearest the options, not the first row ending in "?".
func TestLastMessageQuotesGeminiQuestionNearestOptions(t *testing.T) {
	engine := engine(t)
	pane := " > Read https://example.com and tell me, what is its main heading?\n" +
		"▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀\n\n" +
		"╭──────────────────────────────────────────────────────────────────────╮\n" +
		"│ Read https://example.com and tell me, what is its main heading?      │\n" +
		"│                                                                      │\n" +
		"│ URLs to fetch:                                                       │\n" +
		"│  - https://example.com/                                              │\n" +
		"│ Do you want to proceed?                                              │\n" +
		"│                                                                      │\n" +
		"│ ● 1. Allow once                                                      │\n" +
		"│   2. Allow for this session                                          │\n" +
		"│   3. No, suggest changes (esc)                                       │\n" +
		"╰──────────────────────────────────────────────────────────────────────╯"
	if line, anchored, ok := engine.LastMessage("gemini", pane); !ok || !anchored || line != "Do you want to proceed?" {
		t.Fatalf("web_fetch dialog quote = %q anchored=%v ok=%v, want the dialog's question", line, anchored, ok)
	}
}

// A question wider than the pane wraps across rows; the quote joins them.
func TestLastMessageJoinsWrappedGeminiQuestion(t *testing.T) {
	engine := engine(t)
	pane := " > Ask me which shell I prefer.\n" +
		"▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀\n\n" +
		"╭──────────────────────────────────────────────────────────────────────╮\n" +
		"│ ? Ask User                                                           │\n" +
		"│ Which shell do you prefer for daily work on remote servers and on   │\n" +
		"│ local machines alike?                                                      │\n" +
		"│                                                                      │\n" +
		"│ ● 1. bash                                                            │\n" +
		"│   2. zsh                                                             │\n" +
		"╰──────────────────────────────────────────────────────────────────────╯"
	want := "Which shell do you prefer for daily work on remote servers and on local machines alike?"
	if line, anchored, ok := engine.LastMessage("gemini", pane); !ok || !anchored || line != want {
		t.Fatalf("wrapped question quote = %q anchored=%v ok=%v, want %q", line, anchored, ok, want)
	}
}

// A question's wrapped rows are measured in terminal cells: a wide-character
// word that fits by rune count can still not fit on the row above it.
func TestLastMessageJoinsWrappedGeminiQuestionByCells(t *testing.T) {
	engine := engine(t)
	pane := " > Ask me.\n" +
		"▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀\n\n" +
		"╭──────────────────────────────────────────────────────────────────────╮\n" +
		"│ ? Ask User                                                           │\n" +
		"│ Which shell do you prefer for daily work on remote servers           │\n" +
		"│ 世界你好吗 and more?                                                 │\n" +
		"│                                                                      │\n" +
		"│ ● 1. bash                                                            │\n" +
		"╰──────────────────────────────────────────────────────────────────────╯"
	want := "Which shell do you prefer for daily work on remote servers 世界你好吗 and more?"
	if line, anchored, ok := engine.LastMessage("gemini", pane); !ok || !anchored || line != want {
		t.Fatalf("wide-character question quote = %q anchored=%v ok=%v, want %q", line, anchored, ok, want)
	}
}

// A list item that fills its row does not continue the question below it.
func TestLastMessageKeepsFullListRowOutOfGeminiQuestion(t *testing.T) {
	engine := engine(t)
	pane := " > Fetch it.\n" +
		"▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀\n\n" +
		"╭──────────────────────────────────────────────────────────────────────╮\n" +
		"│ URLs to fetch:                                                       │\n" +
		"│ - https://example.com/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa   │\n" +
		"│ Do you want to proceed?                                              │\n" +
		"│                                                                      │\n" +
		"│ ● 1. Allow once                                                      │\n" +
		"╰──────────────────────────────────────────────────────────────────────╯"
	if line, anchored, ok := engine.LastMessage("gemini", pane); !ok || !anchored || line != "Do you want to proceed?" {
		t.Fatalf("quote with a full URL row = %q anchored=%v ok=%v, want the dialog's question", line, anchored, ok)
	}
}

func TestFullTurnTextBounds(t *testing.T) {
	engine := engine(t)
	cases := []struct {
		name, pane, want string
	}{
		{
			name: "gemini opens on its indented marker",
			pane: " > Reply with exactly: GEMINI ECHO TEST DONE.\n" +
				"▀▀▀▀▀▀▀▀▀▀▀▀\n" +
				"✦ GEMINI ECHO TEST DONE.\n" +
				"  a second row of the same reply.\n" +
				"                  ? for shortcuts\n" +
				" >   Type your message or @path/to/file",
			want: "✦ GEMINI ECHO TEST DONE.\n  a second row of the same reply.",
		},
		{
			name: "gemini drops its approval banner beside a skills count",
			pane: " > Reply with exactly: GEMINI ECHO TEST DONE.\n" +
				"✦ GEMINI ECHO TEST DONE.\n" +
				"                  ? for shortcuts\n" +
				" Shift+Tab to accept edits                          2 skills\n" +
				" >   Type your message or @path/to/file",
			want: "✦ GEMINI ECHO TEST DONE.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text, _, ok := engine.FullTurnText("gemini", tc.pane)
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
	pending := " > new question that wraps\n  continuation of the new question\n > "
	for _, answered := range []bool{false, true} {
		pane, want := pending, ""
		if answered {
			pane = " > original question\n✦ Previous answer.\n\n" + pending
			want = "✦ Previous answer."
		}
		if got, _, ok := engine.FullTurnText("gemini", pane); !ok || got != want {
			t.Fatalf("answered=%v: copied %q, ok=%v; want %q", answered, got, ok, want)
		}
	}
}
