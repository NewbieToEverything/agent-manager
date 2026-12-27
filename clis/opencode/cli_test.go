package opencode

import (
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/status"
)

func TestMain(m *testing.M) { clitest.Main(m, fakes) }

func engine(t *testing.T) *status.Engine {
	t.Helper()
	return clitest.Engine(t, "opencode", CLI)
}

// Fixtures below are captured from real opencode panes (2026-07-16).
func TestDefaultRulesRealPanes(t *testing.T) {
	engine := engine(t)
	cases := []struct {
		name string
		pane string
		want string
	}{
		{"opencode running (real capture, 2.1.1)",
			"  ┃  write a haiku\n  ┃\n     ⠸ Thinking\n  ┃\n  ┃  Build · Big Pickle OpenCode\n  ╹▀▀▀▀\n   ■■■■■■⬝⬝ esc interrupt          shift+tab agents  ctrl+p commands", status.Working},
		{"opencode streaming with no spinner row (real capture, 2.1.1)",
			"     32\n     33\n  ┃\n  ┃  Build · Big Pickle OpenCode\n  ╹▀▀▀▀\n   ⬝■■■■■■⬝ esc interrupt          shift+tab agents  ctrl+p commands", status.Working},
		{"opencode esc pressed once, turn still running (real capture, 2.1.1)",
			"     ⠹ Thinking\n  ┃\n  ┃  Build · Big Pickle OpenCode\n  ╹▀▀▀▀\n   ⬝⬝⬝⬝⬝⬝⬝⬝ esc again to interrupt     shift+tab agents  ctrl+p commands", status.Working},
		{"opencode turn ended on a question",
			"     hey. what need?\n     Build · GLM-5.3 · 22.0s · 12.1 tok/s\n  ┃\n  ╹▀▀▀▀\n   /home/dev  ctrl+p commands", status.Waiting},
		{"opencode fresh prompt, nothing ran yet",
			"  ┃  Ask anything... \"What is the tech stack of this project?\"\n  tab agents  ctrl+p commands", status.Idle},
		{"opencode finished with duration (real capture, 2.1.1)",
			"     Both tasks are done.\n     Build · Big Pickle · 4.2s · 35.3 tok/s\n  ┃\n  ┃\n  ┃  Build · Big Pickle OpenCode\n  ╹▀▀▀▀\n  /home/dev        5.7K (3%)  ctrl+p commands", status.Finished},
		{"opencode finished beside the side panel (real capture, 2.1.1)",
			"     files or subdirectories exist yet.\n     Build · Big Pickle · 4.7s · 17.4 tok/s                                      Connect from 75+\n  ┃                                                                                   Claude, GPT, Gemin\n  ┃\n  ┃  Build · Big Pickle OpenCode\n  ╹▀▀▀▀", status.Finished},
		{"opencode plain-text question",
			"     What color are you thinking?\n     Build · GLM-5.3 · 9.7s · 20.0 tok/s\n  ┃\n  ┃  Build · GLM-5.3 Z.AI Coding Plan\n  ╹▀▀▀▀", status.Waiting},
		{"opencode old question, newer statement turn",
			"     What color?\n     Build · GLM-5.3 · 9.7s · 20.0 tok/s\n     DONE\n     Build · GLM-5.3 · 4.2s · 2.0 tok/s\n  ┃\n  ╹▀▀▀▀", status.Finished},
		{"opencode question with trailing pad from ansi capture",
			"     Which fruit do you want to know more about?   \n     Build · GLM-5.3 · 10.4s · 9.0 tok/s   \n     \n  ┃     \n  ┃  Build · GLM-5.3 Z.AI Coding Plan   \n  ╹▀▀▀▀", status.Waiting},
		{"opencode turn died on a provider error (real capture, 2.1.1)",
			"  ┃  Say hi\n  ┃\n     Error: invalid x-api-key\n     Build · Claude Sonnet 4.5 (latest) · 467ms\n  ┃\n  ┃\n  ┃  Build · Claude Sonnet 4.5 (latest) Anthropic\n  ╹▀▀▀▀\n  /home/dev          shift+tab agents  ctrl+p commands", status.Errored},
		{"opencode provider error under the side panel (real capture, 2.1.1)",
			"  ┃  Say hi                                                                      • agent-manager             Connected\n  ┃\n     Error: invalid x-api-key\n     Build · Claude Sonnet 4.5 (latest) · 332ms\n                                                                                   ⬖ Getting started                ✕\n                                                                                     OpenCode includes free models so\n                                                                                     you can start immediately.\n  ┃                                                                                  Claude, GPT, Gemini etc\n  ┃\n  ┃                                                                                  Connect provider        /connect\n  ┃  Build · Claude Sonnet 4.5 (latest) Anthropic\n  ╹▀▀▀▀\n  /home/dev                                    shift+tab agents  ctrl+p commands", status.Errored},
		{"opencode provider error, newer turn finished",
			"     Error: invalid x-api-key\n     Build · Claude Sonnet 4.5 (latest) · 467ms\n  ┃  Say hi\n  ┃\n     Hi!\n     Build · Big Pickle · 1.5s · 17.6 tok/s\n  ┃\n  ╹▀▀▀▀", status.Finished},
		{"opencode turn interrupted with esc (real capture, 2.1.1)",
			"     one, and a\n     Build · Big Pickle · 4.2s · interrupted\n  ┃\n  ┃\n  ┃  Build · Big Pickle OpenCode\n  ╹▀▀▀▀\n  /home/dev        shift+tab agents  ctrl+p commands", status.Idle},
		{"opencode out of credits",
			"  ┃  This request requires more credits, or fewer max_tokens.", status.Errored},
		{"opencode usage limit reached",
			"  ┃  Usage limit reached. It will reset in 4 hours.\n  ╹▀▀▀▀", status.Errored},
		{"opencode long duration",
			"     All finished here.\n     Build · GLM-5.3 · 1m 22s · 8.0 tok/s\n  ┃\n  ╹▀▀▀▀", status.Finished},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, _ := engine.Match("opencode", tc.pane); got != tc.want {
				t.Fatalf("Match(%s) = %q want %q", tc.name, got, tc.want)
			}
		})
	}
}

func TestOpenCodeDialogRulesDoNotReadOldTranscript(t *testing.T) {
	engine := engine(t)
	cases := []struct {
		name string
		old  string
	}{
		{"permission title", "  ┃  △ Permission required was shown earlier\n"},
		{"question footer", "  ┃  ⇆ tab  enter submit  esc dismiss\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pane := tc.old +
				"     Build · GLM-5.3 · 4.2s · 2.0 tok/s\n" +
				"  ┃\n" +
				"  ╹▀▀▀▀\n" +
				"  /home/dev  ctrl+p commands"
			if got, matched := engine.Match("opencode", pane); got != status.Finished || !matched {
				t.Fatalf("Match() = (%q, %t) want (%q, true)", got, matched, status.Finished)
			}
			if got, matched := engine.RuleMatch("opencode", pane); matched {
				t.Fatalf("RuleMatch() = (%q, %t) want no dialog rule", got, matched)
			}
			if hold := engine.TypingHold("opencode", pane); hold != "" {
				t.Fatalf("TypingHold() = %q want no hold", hold)
			}
		})
	}
}

func TestOpenCodeDialogRulesDoNotReadWorkingToolOutput(t *testing.T) {
	engine := engine(t)
	cases := []struct {
		name   string
		output string
	}{
		{"permission title", "  ┃  2:\"  ┃  △ Permission required\\n\" +\n"},
		{"question footer", "  ┃  1:\"  ┃  ↑↓ select  enter submit  esc dismiss\\n\" +\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pane := "  ┃  ⠼ grep dialog text\n" +
				tc.output +
				"  ┃\n\n" +
				"  ┃\n" +
				"  ┃  Build auto · Big Pickle OpenCode Zen\n" +
				"  ╹▀▀▀▀\n" +
				"   ⬝⬝⬝⬝■■■■  esc interrupt"
			if got, matched := engine.Match("opencode", pane); got != status.Working || !matched {
				t.Fatalf("Match() = (%q, %t) want (%q, true)", got, matched, status.Working)
			}
			if got, matched := engine.RuleMatch("opencode", pane); matched {
				t.Fatalf("RuleMatch() = (%q, %t) want no dialog rule", got, matched)
			}
			if hold := engine.TypingHold("opencode", pane); hold != status.Working {
				t.Fatalf("TypingHold() = %q want %q", hold, status.Working)
			}
		})
	}
}

func TestOpenCodeDialogsClassifyAsWaiting(t *testing.T) {
	engine := engine(t)
	cases := []struct {
		name string
		pane string
	}{
		{"permission request", "  ┃  ⠦ ls -la .\n" +
			"  ┃  △ Permission required\n" +
			"  ┃    # Shell command\n" +
			"  ┃  $ ls -la .\n" +
			"  ┃   Allow once   Allow always   Reject          ctrl+f fullscreen  ⇆ select  enter confirm"},
		{"always allow confirmation", "  ┃  ⠦ ls -la .\n" +
			"  ┃  △ Always allow\n" +
			"  ┃  This will allow bash until OpenCode is restarted.\n" +
			"  ┃   Confirm   Cancel                         ⇆ select  enter confirm"},
		{"permission rejection explanation", "  ┃  ⠦ ls -la .\n" +
			"  ┃  △ Reject permission\n" +
			"  ┃  Tell OpenCode what to do differently\n" +
			"  ┃                                             enter confirm  esc cancel"},
		{"permission title clipped in a narrow pane", "  ┃  ⠦ ls -la .\n" +
			"  ┃\n" +
			"  ┃  △Permissio\n" +
			"  ┃   n require\n" +
			"  ┃   d"},
		{"single-select question", "     → Asked 1 question\n" +
			"  ┃  What should the new line be?\n" +
			"  ┃  1. Race-enabled test command\n" +
			"  ┃  2. Type your own answer\n" +
			"  ┃  ↑↓ select  enter submit  esc dismiss\n" +
			"  ┃"},
		{"multi-select question", "     → Asked 2 questions\n" +
			"  ┃  Scope\n" +
			"  ┃  Which checks should run? (select all that apply)\n" +
			"  ┃  1. [ ] Race tests\n" +
			"  ┃  ⇆ tab  ↑↓ select  enter toggle  esc dismiss\n" +
			"  ┃"},
		{"multi-question confirmation", "     → Asked 2 questions\n" +
			"  ┃  First: Race tests\n" +
			"  ┃  Second: Linux\n" +
			"  ┃  ⇆ tab  enter submit  esc dismiss\n" +
			"  ┃"},
		{"question footer wrapped in a narrow pane", "     → Asked 2 questions\n" +
			"  ┃  Review\n" +
			"  ┃  ⇆   enter    esc\n" +
			"  ┃  tab submit   dismiss\n" +
			"  ┃"},
		{"custom answer editor", "     → Asked 1 question\n" +
			"  ┃  What should change?\n" +
			"  ┃  3. Type your own answer\n" +
			"  ┃     Cover every dialog state\n" +
			"  ┃  ↑↓ select  enter submit  esc dismiss\n" +
			"  ┃"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, matched := engine.Match("opencode", tc.pane); got != status.Waiting || !matched {
				t.Fatalf("Match() = (%q, %t) want (%q, true)", got, matched, status.Waiting)
			}
			if got, matched := engine.RuleMatch("opencode", tc.pane); got != status.Waiting || !matched {
				t.Fatalf("RuleMatch() = (%q, %t) want (%q, true)", got, matched, status.Waiting)
			}
			if hold := engine.TypingHold("opencode", tc.pane); hold != status.Waiting {
				t.Fatalf("TypingHold() = %q want %q", hold, status.Waiting)
			}
		})
	}
}

// A turn that died on a provider error ends with its summary under the
// error and a resting footer; the guard must agree with Match that the
// turn stopped, while a turn under an animated footer still holds.
func TestTypingHoldOpencodeDiedTurn(t *testing.T) {
	engine := engine(t)
	cases := []struct {
		name  string
		pane  string
		state string
		hold  string
	}{
		{"provider error at a resting prompt",
			"  ┃  Say hi\n  ┃\n     Error: invalid x-api-key\n     Build · Claude Sonnet 4.5 (latest) · 467ms\n  ┃\n  ┃\n  ┃  Build · Claude Sonnet 4.5 (latest) Anthropic\n  ╹▀▀▀▀\n  /home/dev          shift+tab agents  ctrl+p commands",
			status.Errored, ""},
		{"model still thinking",
			"  ┃  Write a 400 word essay about tmux.\n  ┃\n     ⠸ Thinking\n  ┃\n  ┃\n  ┃  Build · Big Pickle OpenCode\n  ╹▀▀▀▀\n   ■■■■■■⬝⬝ esc interrupt      shift+tab agents  ctrl+p commands",
			status.Working, status.Working},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if state, _ := engine.Match("opencode", testCase.pane); state != testCase.state {
				t.Fatalf("Match() = %q, want %q", state, testCase.state)
			}
			if hold := engine.TypingHold("opencode", testCase.pane); hold != testCase.hold {
				t.Fatalf("TypingHold() = %q, want %q", hold, testCase.hold)
			}
		})
	}
}

func TestInputDraft(t *testing.T) {
	engine := engine(t)
	// A gutter composer sits above its cutoff, so the text after the
	// cutoff match is the box's border fill, not what was typed — even
	// when a typed line is sitting right there in the gutter.
	pane := "┃\n" +
		"┃ fix the flaky test\n" +
		"╹▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀\n" +
		" ■⬝⬝⬝⬝⬝⬝  esc interrupt"
	if _, ok := engine.InputDraft("opencode", pane); ok {
		t.Fatal("a gutter composer's border fill must not read as a draft")
	}
}

// The composer rows are the ones OpenCode was captured drawing.
func TestComposerTellsADraftFromTheHint(t *testing.T) {
	engine := engine(t)
	cases := []struct {
		name   string
		styled []string
		caretY int
		want   bool
	}{
		{"opencode hint words in a theme color", []string{"  ┃", "  ┃  \x1b[38;2;128;128;128mAsk anything… \"Fix a TODO\"\x1b[39m", "  ┃", "  ╹▀▀▀"}, 1, false},
		{"opencode draft", []string{"  ┃", "  ┃  \x1b[38;2;238;238;238mfix the login bug", "  ┃", "  ╹▀▀▀"}, 1, true},
		{"opencode blank last line of a draft", []string{"  ┃", "  ┃  fix the login bug", "  ┃  ", "  ┃", "  ╹▀▀▀"}, 2, true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := status.ComposerHoldsDraft(engine, "opencode", strings.Join(test.styled, "\n"), test.caretY); got != test.want {
				t.Fatalf("composer holds a draft = %v, want %v", got, test.want)
			}
		})
	}
}

func TestLastMessage(t *testing.T) {
	engine := engine(t)
	// opencode has no message_start, so its newest content line is the quote.
	line, anchored, ok := engine.LastMessage("opencode",
		"     hey. what need?\n     Build · GLM-5.3 · 22.0s · 12.1 tok/s\n  ┃\n  ╹▀▀▀▀")
	if !ok || anchored || line != "hey. what need?" {
		t.Fatalf("opencode fallback quote = %q ok=%v", line, ok)
	}
	// A wide pane draws opencode's side panel to the right of the transcript,
	// with rows of its own under the turn summary.
	line, _, ok = engine.LastMessage("opencode",
		"     Hi!\n     Build · Big Pickle · 2.6s · 5.5 tok/s\n                                                                                   ⬖ Getting started                ✕\n                                                                                     Connect from 75+ providers to\n  ┃                                                                                  Claude, GPT, Gemini etc\n  ┃\n  ╹▀▀▀▀")
	if !ok || line != "Hi!" {
		t.Fatalf("opencode quote beside the side panel = %q ok=%v", line, ok)
	}
	if engine.HasMessageStart("opencode") {
		t.Fatal("HasMessageStart should be false for opencode")
	}
}

// Echo shapes verified live on 2026-08-23 on opencode v1.18.21: a ┃ gutter echo
// above the reply, the composer block on the cutoff.
func TestLastUserEcho(t *testing.T) {
	engine := engine(t)
	pane := "  ┃\n" +
		"  ┃  Reply with exactly: OPENCODE ECHO TEST DONE.\n" +
		"  ┃\n" +
		"     OPENCODE ECHO TEST DONE.\n" +
		"     Build · Gemini 3.6 Flash · 2.6s · 3.0 tok/s\n" +
		"  ┃\n" +
		"  ┃\n" +
		"  ┃  Build · Gemini 3.6 Flash Google\n" +
		"  ╹▀▀▀▀▀▀▀▀▀▀▀▀"
	if echoed, ok := engine.LastUserEcho("opencode", pane); !ok || echoed != "Reply with exactly: OPENCODE ECHO TEST DONE." {
		t.Fatalf("opencode echo = %q ok=%v", echoed, ok)
	}
	if line, _, ok := engine.LastMessage("opencode", pane); !ok || line != "OPENCODE ECHO TEST DONE." {
		t.Fatalf("opencode reply = %q ok=%v", line, ok)
	}

	// opencode draws a command, its output and a written file in the
	// prompt's own gutter (real capture, 2.1.1). The prompt opens the
	// turn, so it is the first gutter text under the previous summary,
	// and a wrapped prompt reads from its first row.
	toolPane := "     gamma\n" +
		"     Build · Big Pickle · 11.3s · 4.2 tok/s\n" +
		"  ┃\n" +
		"  ┃  Create /tmp/proj/poem.txt with three short lines about rain,\n" +
		"  ┃  then say done\n" +
		"  ┃\n" +
		"     + Thought · 953ms\n" +
		"  ┃\n" +
		"  ┃  $ printf 'alpha\\nbeta\\n'\n" +
		"  ┃\n" +
		"  ┃  alpha\n" +
		"  ┃\n" +
		"  ┃  beta\n" +
		"  ┃\n" +
		"  ┃  # Wrote /tmp/proj/poem.txt\n" +
		"  ┃\n" +
		"  ┃   1 Rain taps softly on the glass,\n" +
		"  ┃   2 Puddles stitch the quiet street,\n" +
		"  ┃\n" +
		"     done — poem.txt created.\n" +
		"     Build · Big Pickle · 7.1s · 24.4 tok/s\n" +
		"  ┃\n" +
		"  ┃  Build · Big Pickle OpenCode\n" +
		"  ╹▀▀▀▀"
	if echoed, ok := engine.LastUserEcho("opencode", toolPane); !ok || echoed != "Create /tmp/proj/poem.txt with three short lines about rain," {
		t.Fatalf("opencode echo beside tool rows = %q ok=%v", echoed, ok)
	}
	running := toolPane[strings.Index(toolPane, "  ┃  Create"):strings.Index(toolPane, "  ┃  # Wrote")] + "  ┃\n  ┃  Build · Big Pickle OpenCode\n  ╹▀▀▀▀"
	if echoed, ok := engine.LastUserEcho("opencode", running); !ok || echoed != "Create /tmp/proj/poem.txt with three short lines about rain," {
		t.Fatalf("opencode echo while the command runs = %q ok=%v", echoed, ok)
	}
	// With the prompt scrolled off, the command's own rows are not it,
	// whether the pane starts on the command or on output opencode clipped
	// at the top (real capture, 2.1.1, 20 rows).
	for _, scrolled := range []string{
		"  ┃  $ printf 'alpha\\nbeta\\n'\n  ┃\n  ┃   1 Rain taps softly on the glass,\n  ┃\n  ┃  Build · Big Pickle OpenCode\n  ╹▀▀▀▀",
		"   New session                   +\n  ┃  (5 earlier lines)\n  ┃  f\n  ┃  g\n  ┃\n\n     Build · Big Pickle · 4.7s · 23.7 tok/s\n\n  ┃\n  ┃\n  ┃  Build · Big Pickle OpenCode\n  ╹▀▀▀▀",
	} {
		if echoed, ok := engine.LastUserEcho("opencode", scrolled); !ok || echoed != "" {
			t.Fatalf("opencode echo with the prompt scrolled off = %q ok=%v", echoed, ok)
		}
	}
}

// The turn bound reads a prompt the way LastUserEcho does, so the model footer
// opencode spells in the ┃ gutter its echoes use cannot pass for one. A reply
// body that renders indented is content, not a wrapped prompt's tail. Row
// shapes as verified live in TestLastUserEcho.
func TestFullTurnTextBounds(t *testing.T) {
	engine := engine(t)
	cases := []struct {
		name, pane, want string
	}{
		{
			name: "opencode keeps an indented reply under its gutter footer",
			pane: "  ┃\n" +
				"  ┃  Reply with exactly: OPENCODE ECHO TEST DONE.\n" +
				"  ┃\n" +
				"     OPENCODE ECHO TEST DONE.\n" +
				"     Build · Gemini 3.6 Flash · 2.6s · 3.0 tok/s\n" +
				"  ┃\n" +
				"  ┃  Build · Gemini 3.6 Flash Google\n" +
				"  ╹▀▀▀▀▀▀▀▀▀▀▀▀",
			want: "     OPENCODE ECHO TEST DONE.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text, _, ok := engine.FullTurnText("opencode", tc.pane)
			if !ok {
				t.Fatal("ok should be true")
			}
			if text != tc.want {
				t.Fatalf("FullTurnText =\n%q\nwant\n%q", text, tc.want)
			}
		})
	}
}

func TestPlainPaneLeavesOutTheComposerHint(t *testing.T) {
	engine := engine(t)
	below := 99
	clitest.WantPlainPane(t, engine, "opencode", "opencode hint in a stopped screen", []string{"  ┃  sent", "", "  ┃", "  ┃  Ask anything… \"Fix a TODO\"", "  ┃", "  ┃  Build · Claude", "  ╹▀▀▀", "  footer"}, below, []string{"  ┃  sent", "", "  ┃", "  ┃", "  ┃", "  ┃  Build · Claude", "  ╹▀▀▀", "  footer"})
	clitest.WantPlainPane(t, engine, "opencode", "opencode draft in a stopped screen", []string{"  ┃", "  ┃  fix the login bug", "  ┃", "  ┃  Build · Claude", "  ╹▀▀▀"}, below, []string{"  ┃", "  ┃  fix the login bug", "  ┃", "  ┃  Build · Claude", "  ╹▀▀▀"})
	clitest.WantPlainPane(t, engine, "opencode", "opencode hint told by its words", []string{"  ┃", "  ┃  Ask anything… \"Fix a TODO\"", "  ┃", "  ╹▀▀▀"}, 1, []string{"  ┃", "  ┃", "  ┃", "  ╹▀▀▀"})
}
