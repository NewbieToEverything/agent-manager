package grok

import (
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/status"
)

func TestMain(m *testing.M) { clitest.Main(m, fakes) }

func engine(t *testing.T) *status.Engine {
	t.Helper()
	return clitest.Engine(t, "grok", CLI)
}

// Fixtures below are captured from real grok Build panes (2026-07-18).
func TestGrokRealPanes(t *testing.T) {
	engine := engine(t)
	cases := []struct {
		name string
		pane string
		want string
	}{
		{"grok idle at prompt",
			"  Tip: Press Ctrl+O to toggle auto-approve mode.\n  ╭────────────────────────────╮\n  │ ❯                        │\n  ╰──────────── Grok 4.5 (high) ─╯\n  Shift+Tab:mode  │  Ctrl+x:shortcuts", status.Idle},
		{"grok active turn (braille spinner)",
			"     Deleting victim.txt.\n    ⠹ Delete victim.txt with rm… 2.5s                6.0s ⇣32.4k [↓][stop]\n  ╭────────────────────────────╮\n  │ ❯                        │\n  ╰──────────── Grok 4.5 (high) ─╯\n  Shift+Tab:mode  │  Ctrl+x:shortcuts", status.Working},
		{"grok waiting-for-response spinner",
			"    ⠴ Waiting for response… 1.8s                            1.8s ⇣15.4k [stop]\n  ╭────────────────────────────╮\n  │ ❯                        │\n  ╰──────────── Grok 4.5 (high) ─╯\n  Shift+Tab:mode  │  Ctrl+x:shortcuts", status.Working},
		{"grok finished turn",
			"     ❯ count from 1 to 5\n     1\n     2\n     done\n     Worked for 5.0s.               stop  [hooks: 2]\n\n  ╭────────────────────────────╮\n  │ ❯                        │\n  ╰──────────── Grok 4.5 (high) ─╯\n  Shift+Tab:mode  │  Ctrl+x:shortcuts", status.Finished},
		{"grok finished, whole-second duration",
			"     Deleted victim.txt.\n     Worked for 25s.               stop  [hooks: 2]\n\n  ╭────────────────────────────╮\n  │ ❯                        │\n  ╰──────────── Grok 4.5 (high) ─╯\n  Shift+Tab:mode  │  Ctrl+x:shortcuts", status.Finished},
		// 2026-07-21: finished lines often drop the trailing period; "stop" still marks end.
		{"grok finished, no trailing period",
			"     Twin switch fired.\n     Worked for 4m1s               stop  [hooks: 2]\n\n  ╭────────────────────────────╮\n  │ ❯                        │\n  ╰──────────── Grok 4.5 (high) ─╯\n  Shift+Tab:mode  │  Ctrl+x:shortcuts", status.Finished},
		// Live subagent timers print "Worked for 1m20s" without stop; must not end the turn.
		{"grok live subagent timer is not turn end",
			"     Worked for 1m20s\n     Worked for 1m21s\n    ⠼ Thinking… 3.0s                            1m32s ⇣15.4k [↓][stop]\n  ╭────────────────────────────╮\n  │ ❯                        │\n  ╰──────────── Grok 4.5 (high) ─╯\n  Shift+Tab:mode  │  Ctrl+x:shortcuts", status.Working},
		{"grok finished with scrollbar chrome",
			"     Worked for 9.5s.               stop  [hooks: 2]   █\n                                                                                          █\n\n  ╭────────────────────────────╮\n  │ ❯                        │\n  ╰──────────── Grok 4.5 (high) ─╯\n  Shift+Tab:mode  │  Ctrl+x:shortcuts", status.Finished},
		{"grok plain-text question ends the turn",
			"     Which feature do you want, A or B?\n     Worked for 3.2s.            stop  [hooks: 2]\n\n  ╭────────────────────────────╮\n  │ ❯                        │\n  ╰──────────── Grok 4.5 (high) ─╯\n  Shift+Tab:mode  │  Ctrl+x:shortcuts", status.Waiting},
		{"grok old question, newer statement turn",
			"     Which one?\n     Worked for 4s.               stop  [hooks: 2]\n     All done now.\n     Worked for 2s.               stop  [hooks: 2]\n\n  ╭────────────────────────────╮\n  │ ❯                        │\n  ╰──────────── Grok 4.5 (high) ─╯\n  Shift+Tab:mode  │  Ctrl+x:shortcuts", status.Finished},
		{"grok first-run trust dialog",
			"                  Do you trust the contents of this directory?\n                         /home/somebody/projects\n\n            Grok Build may run or modify contents in this directory,\n                             posing security risks.\n\n                         Yes, proceed                 y\n                         No, quit                     n", status.Waiting},
		{"grok approval dialog (input box replaced)",
			"  ┃  Remove victim2.txt file\n  ┃  rm victim2.txt\n  ┃\n  ┃  1 (●) Yes, and don't ask again for anything (always-approve mode)\n  ┃  2 (○) Yes, proceed\n  ┃  3 (○) No, reject (type to add feedback)\n  ┃\n\n  1/3:select  │  Ctrl+o:always-approve  │  Ctrl+c:cancel", status.Waiting},
		{"grok errored",
			"  error: request failed\n  │ ❯                    │", status.Errored},
		{"grok rate limit",
			"     You've hit the rate limit for your plan. Upgrade your account or try again later.\n  ╭────────────────────────────╮\n  │ ❯                        │\n  ╰──────────── Grok 4.5 (high) ─╯", status.Errored},
		{"grok free usage limit",
			"     You hit your free usage limit.\n  ╭────────────────────────────╮\n  │ ❯                        │\n  ╰──────────── Grok 4.5 (high) ─╯", status.Errored},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, _ := engine.Match("grok", tc.pane); got != tc.want {
				t.Fatalf("Match(%s) = %q want %q", tc.name, got, tc.want)
			}
		})
	}
}

func TestGrokInputPrefixBoxedAndMinimal(t *testing.T) {
	engine := engine(t)
	cases := []struct {
		name   string
		row    string
		prefix string
		ok     bool
	}{
		{"boxed empty", " │ ❯                        │", " │ ❯", true},
		{"boxed draft", " │ ❯ hello                  │", " │ ❯", true},
		{"minimal empty", "❯", "❯", true},
		{"minimal draft", "❯ hello", "❯", true},
		{"indented user turn", "     ❯ count from 1 to 5", "", false},
		{"shortcuts bar", " →:expand  │  Ctrl+e:collapse thinking  │  Ctrl+x:shortcuts", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			prefix, ok := engine.InputPrefix("grok", c.row)
			if prefix != c.prefix || ok != c.ok {
				t.Fatalf("InputPrefix = (%q, %v), want (%q, %v)", prefix, ok, c.prefix, c.ok)
			}
		})
	}
}

func TestGrokActivityRegionBoxedAndMinimal(t *testing.T) {
	engine := engine(t)
	boxed := "     ❯ count from 1 to 5\n  ╭────╮\n  │ ❯                        │\n"
	region, ok := engine.ActivityRegion("grok", boxed)
	if !ok || !strings.Contains(region, "count from 1 to 5") {
		t.Fatalf("boxed region = %q ok=%v", region, ok)
	}
	minimal := "◆ session_start\nminimal · /help\n❯\nGrok 4.6 (medium)\n"
	region, ok = engine.ActivityRegion("grok", minimal)
	if !ok || !strings.Contains(region, "session_start") {
		t.Fatalf("minimal region = %q ok=%v", region, ok)
	}
	if _, ok := engine.ActivityRegion("grok", "     ❯ count from 1 to 5\n     done\n"); ok {
		t.Fatal("an indented grok user turn was treated as the composer")
	}
}

// The composer rows are the ones Grok Build was captured drawing.
func TestComposerTellsADraftFromTheHint(t *testing.T) {
	engine := engine(t)
	rule := strings.Repeat("─", 40)
	cases := []struct {
		name   string
		styled []string
		caretY int
		want   bool
	}{
		{"grok empty box", []string{"  ╭" + rule + "╮", "  │ ❯" + strings.Repeat(" ", 38) + "│", "  ╰" + rule + "╯"}, 1, false},
		{"grok draft in its box", []string{"  ╭" + rule + "╮", "  │ ❯ Unsent draft" + strings.Repeat(" ", 25) + "│", "  ╰" + rule + "╯"}, 1, true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := status.ComposerHoldsDraft(engine, "grok", strings.Join(test.styled, "\n"), test.caretY); got != test.want {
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
		{"1.0.50/finished-de-locale.txt", false},
		{"1.0.50/minimal-two-prompts.txt", false},
		{"1.0.46/queued.txt", false},
		{"1.0.46/queued-draft.txt", true},
	}
	for _, test := range cases {
		t.Run(test.frame, func(t *testing.T) {
			if got := clitest.ComposerHoldsDraft(t, engine, "grok", clitest.Pane(t, test.frame), false); got != test.want {
				t.Fatalf("composer holds a draft = %v, want %v", got, test.want)
			}
		})
	}
}

// Grok's approval dialog replaces the composer, so the pane has no
// cutoff. The quote is the approval line nearest the options. The
// 1/3:select footer is what a row would show if the dialog had no
// question. Frame from a live grok Build pane (2026-07-18).
func TestLastMessageQuotesAGrokApproval(t *testing.T) {
	engine := engine(t)
	pane := "  ┃  Remove victim2.txt file\n" +
		"  ┃  rm victim2.txt\n" +
		"  ┃\n" +
		"  ┃  1 (●) Yes, and don't ask again for anything (always-approve mode)\n" +
		"  ┃  2 (○) Yes, proceed\n" +
		"  ┃  3 (○) No, reject (type to add feedback)\n" +
		"  ┃\n" +
		"\n" +
		"  1/3:select  │  Ctrl+o:always-approve  │  Ctrl+c:cancel"
	quote, anchored, ok := engine.LastMessage("grok", pane)
	if !ok || !anchored || quote != "rm victim2.txt" {
		t.Fatalf("quote = %q anchored=%v ok=%v, want the approval line, not the select footer", quote, anchored, ok)
	}
}

func TestGrokLastMessageSkipsChrome(t *testing.T) {
	engine := engine(t)

	fullscreen := "    created pr?                                          2:14 AM\n" +
		"    ◆ user_prompt_submit  [hooks: 1]\n" +
		"    No PR yet. I'll commit the worktree branch and open one.  2:14 AM\n" +
		"    COPIED (53 bytes, 1 line)\n" +
		"    Worked for 1m27s\n" +
		" Help improve Grok                               [Opt out] [Opt in]\n" +
		" Off by default. Opt-in to allow SpaceXAI to retain coding data, e.g., prompts,\n" +
		" Read Terms and Privacy Policy.\n" +
		" ╭────────────────────────────╮\n" +
		" │ ❯                        │\n" +
		" ╰──────────── Grok 4.6 (high) ─╯\n"
	line, anchored, ok := engine.LastMessage("grok", fullscreen)
	if !ok || anchored {
		t.Fatalf("fullscreen grok: anchored=%v ok=%v, want unanchored ok", anchored, ok)
	}
	if line != "COPIED (53 bytes, 1 line)" {
		t.Fatalf("fullscreen grok quote = %q, want the last reply line", line)
	}

	minimal := "◆ session_start\n" +
		"      ✓ global/settings:session_start[0].hooks[0] (70ms)\n" +
		"reply with the single word pong and nothing else\n" +
		"◆ user_prompt_submit\n" +
		"      ✓ global/computer-use:user_prompt_submit[0].hooks[0] (83ms)\n" +
		"pong\n" +
		"Worked for 3.7s\n" +
		"minimal · /help\n" +
		"❯\n" +
		"Grok 4.6 (xhigh) · always-approve · 33K / 500K (7%) · ctrl+o transcript\n"
	line, anchored, ok = engine.LastMessage("grok", minimal)
	if !ok || anchored {
		t.Fatalf("minimal grok: anchored=%v ok=%v, want unanchored ok", anchored, ok)
	}
	if line != "pong" {
		t.Fatalf("minimal grok quote = %q, want the reply", line)
	}

	if echoed, ok := engine.LastUserEcho("grok", fullscreen); !ok || echoed != "" {
		t.Fatalf("a pane with no prompt row echoes nothing, LastUserEcho ok=%v echo=%q", ok, echoed)
	}
}

// grok 1.0.50 echoes a sent prompt behind ❯: indented with a clock at the
// row's right edge under fullscreen, flush-left under --minimal. The clock
// reads the same under a German locale. The rows a long prompt wrapped
// onto stay out of the copied reply.
func TestGrokEchoesItsPrompt(t *testing.T) {
	engine := engine(t)
	for _, tc := range []struct{ capture, prompt, reply string }{
		{"finished-wrapped-prompt", "Reply with exactly the word OK and nothing else. This sentence is only padding", "     OK"},
		{"finished-de-locale", "Reply with exactly the word OK.", "     OK"},
		{"minimal-two-prompts", "Now reply with exactly the word YES.", "YES"},
	} {
		t.Run(tc.capture, func(t *testing.T) {
			pane := engine.Plain("grok", clitest.Pane(t, "1.0.50/"+tc.capture+".txt"))
			if echoed, ok := engine.LastUserEcho("grok", pane); !ok || echoed != tc.prompt {
				t.Fatalf("echo = %q ok=%v, want %q", echoed, ok, tc.prompt)
			}
			text, bounded, ok := engine.FullTurnText("grok", pane)
			if !ok || !bounded || !strings.HasPrefix(text, tc.reply) {
				t.Fatalf("copy = %q bounded=%v ok=%v, want it to open on %q", text, bounded, ok, tc.reply)
			}
			if strings.Contains(text, "wraps onto") {
				t.Fatalf("copy kept the prompt's wrapped row: %q", text)
			}
		})
	}
}

func TestGrokCapturedQueue(t *testing.T) {
	engine := engine(t)
	for _, tc := range []struct{ name, want string }{
		{"queued", "the twentieth" + strings.Repeat(" ", 63) + "█"},
		{"queued-draft", "The rig is the mast, boom, stays, shrouds, and sails considered"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pane := engine.Plain("grok", clitest.Pane(t, "1.0.46/"+tc.name+".txt"))
			if line, _, ok := engine.LastMessage("grok", pane); !ok || line != tc.want {
				t.Fatalf("quote = %q ok=%v, want %q", line, ok, tc.want)
			}
			text, _, ok := engine.FullTurnText("grok", pane)
			if !ok || !strings.Contains(text, tc.want) {
				t.Fatalf("copy = %q ok=%v", text, ok)
			}
			for _, chrome := range []string{"Queued", "READY", "Unsent draft", "settings.", "[Dashboard]", "rename it now"} {
				if strings.Contains(text, chrome) {
					t.Errorf("copy includes %q: %q", chrome, text)
				}
			}
		})
	}
}

func TestGrokQuoteSkipsQueue(t *testing.T) {
	engine := engine(t)
	answer := "     #1 First recommendation.\n     The latest useful answer."
	for _, heading := range []string{"   ▾ Queued 1\n     #1 Queued request\n        wrapped continuation", "   ▸ Queued 1", "   ▾ Queued 2\n ┌                       [✗]\n │ #1 Queued request      │\n │ #2 Another request     │\n └                        ┘"} {
		for _, composer := range []string{"  │ ❯ │\n  Enter:send now │ Ctrl+;:queue", "  │ ❯ Unsent draft │\n  Enter:queue │ Ctrl+Enter:send now", "  │ ❯ │\n  x:delete row │ e:edit │ Ctrl+Enter:", "  │ ❯ │"} {
			queue := heading + "\n\n" + composer
			for _, reply := range []string{answer, ""} {
				pane := "     ❯ Recommend an approach.\n\n" + reply + "\n\n" + queue
				want := ""
				if reply != "" {
					want = "The latest useful answer."
				}
				if line, _, ok := engine.LastMessage("grok", pane); !ok || line != want {
					t.Errorf("pane %q: quote = %q ok=%v, want %q", pane, line, ok, want)
				}
				if text, _, ok := engine.FullTurnText("grok", pane); !ok || text != reply {
					t.Errorf("pane %q: copy = %q ok=%v, want %q", pane, text, ok, reply)
				}
			}
		}
	}
}

func TestGrokQuoteSkipsMultilinePromptParagraphs(t *testing.T) {
	engine := engine(t)
	pane := "     ❯ Reply with only READY.\n\n" +
		"       This is paragraph two of my prompt.\n\n" +
		"  │ ❯ │\n  Shift+Tab:mode\n"
	if line, _, ok := engine.LastMessage("grok", pane); !ok || line != "" {
		t.Fatalf("multiline prompt before reply quote = %q ok=%v", line, ok)
	}
	if text, _, ok := engine.FullTurnText("grok", pane); !ok || text != "" {
		t.Fatalf("multiline prompt before reply copy = %q ok=%v", text, ok)
	}
	withReply := strings.Replace(pane, "\n  │ ❯ │", "\n     READY\n\n  │ ❯ │", 1)
	if line, _, ok := engine.LastMessage("grok", withReply); !ok || line != "READY" {
		t.Fatalf("multiline prompt with reply quote = %q ok=%v", line, ok)
	}
	if text, _, ok := engine.FullTurnText("grok", withReply); !ok || text != "     READY" {
		t.Fatalf("multiline prompt with reply copy = %q ok=%v", text, ok)
	}
}

func TestGrokQuoteSkipsWorkspaceHeader(t *testing.T) {
	engine := engine(t)
	header := "  am/grok-test worktree ~/d/agent-manager-worktrees/grok-test 44K / 256K │ [Dashboard]\n\n"
	pane := header + "     ❯ When this is done say hello\n\n  │ ❯ │\n"
	if line, _, ok := engine.LastMessage("grok", pane); !ok || line != "" {
		t.Fatalf("header before reply quote = %q ok=%v", line, ok)
	}
	if text, _, ok := engine.FullTurnText("grok", pane); !ok || text != "" {
		t.Fatalf("header before reply copy = %q ok=%v", text, ok)
	}
	withReply := strings.Replace(pane, "\n  │ ❯ │", "\n     hello\n\n  │ ❯ │", 1)
	if line, _, ok := engine.LastMessage("grok", withReply); !ok || line != "hello" {
		t.Fatalf("header with reply quote = %q ok=%v", line, ok)
	}
}

// A prompt owns the deeper-indented rows it wrapped onto.
func TestFullTurnTextBounds(t *testing.T) {
	engine := engine(t)
	cases := []struct {
		name, pane, want string
	}{
		{
			name: "grok bounds on its prompt, not its turn summary",
			pane: "     ❯ first prompt, long enough to wrap onto    3:46 PM\n" +
				"       a second row\n" +
				"\n" +
				"     Grok answer paragraph one.\n" +
				"     Grok answer paragraph two.\n" +
				"     Worked for 3s. Press ctrl+c to stop\n" +
				"  │ ❯ ",
			want: "     Grok answer paragraph one.\n     Grok answer paragraph two.",
		},
		{
			name: "grok's prompt scrolled off, so its previous turn summary bounds",
			pane: "Grok answer to the first question.\n" +
				"  Worked for 3s. Press ctrl+c to stop\n" +
				"Grok answer to the second question.\n" +
				"  Worked for 5s. Press ctrl+c to stop\n" +
				"│ ❯ ",
			want: "Grok answer to the second question.",
		},
		{
			name: "grok mid-turn bounds on the summary it already drew",
			pane: "Grok answer to the first question.\n" +
				"  Worked for 3s. Press ctrl+c to stop\n" +
				"Grok is answering the second question.\n" +
				"│ ❯ ",
			want: "Grok is answering the second question.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text, _, ok := engine.FullTurnText("grok", tc.pane)
			if !ok {
				t.Fatal("ok should be true")
			}
			if text != tc.want {
				t.Fatalf("FullTurnText =\n%q\nwant\n%q", text, tc.want)
			}
		})
	}
}

// Where nothing in the pane says the turn began - grok's prompt scrolled
// off, and its summary can sit above the capture - the text is the whole
// region, and the caller is told so.
func TestFullTurnTextReportsAnUnboundedCopy(t *testing.T) {
	engine := engine(t)
	bounded := "     ❯ a prompt\n     Grok answered it.\n  │ ❯ "
	if text, isBounded, ok := engine.FullTurnText("grok", bounded); !ok || !isBounded || text != "     Grok answered it." {
		t.Fatalf("bounded grok turn = %q bounded=%v ok=%v", text, isBounded, ok)
	}
	unbounded := "Grok answered something older.\nGrok answered this too.\n│ ❯ "
	text, isBounded, ok := engine.FullTurnText("grok", unbounded)
	if !ok {
		t.Fatal("a grok pane with a composer has a region")
	}
	if isBounded {
		t.Fatal("no prompt and no summary in frame is not a bounded turn")
	}
	if text != "Grok answered something older.\nGrok answered this too." {
		t.Fatalf("unbounded grok copy = %q, want the whole region", text)
	}
}

func TestPlainPaneLeavesOutTheComposerHint(t *testing.T) {
	engine := engine(t)
	const faint, reset = "\x1b[2m", "\x1b[0m"
	clitest.WantPlainPane(t, engine, "grok", "grok hint keeps the side of its box", []string{"  │ ❯ " + faint + "Ask" + reset + "   │"}, 0, []string{"  │ ❯       │"})
}
