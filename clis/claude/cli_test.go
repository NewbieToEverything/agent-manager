package claude

import (
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/status"
)

func TestMain(m *testing.M) { clitest.Main(m, fakes) }

func engine(t *testing.T) *status.Engine {
	t.Helper()
	return clitest.Engine(t, "claude", CLI)
}

// Fixtures below are captured from real claude panes (2026-07-16).
func TestDefaultRulesRealPanes(t *testing.T) {
	engine := engine(t)
	cases := []struct {
		name string
		pane string
		want string
	}{
		{"claude active turn",
			"✳ Drizzling… (6s · thinking with medium effort)\n❯ ", status.Working},
		{"claude long turn",
			"✶ Cooking… (2m14s · esc to interrupt)\n❯ ", status.Working},
		{"claude done at prompt",
			"✻ Cogitated for 13s\n────\n❯ \n────\n  ⏵⏵ bypass permissions on", status.Finished},
		{"claude done, blank line before separator (real capture)",
			"✻ Cooked for 10s\n\n────\n❯ \n────\n  ▎ ○ Haiku 4.5", status.Finished},
		{"claude prompt with nbsp (real capture)",
			"✻ Cooked for 13s\n────\n❯ \n────\n  ⏵⏵ bypass permissions on", status.Finished},
		{"claude trust dialog",
			" ❯ 1. Yes, I trust this folder\n   2. No, exit\n Enter to confirm · Esc to cancel", status.Waiting},
		{"claude dialog footer after nbsp",
			"Review your answers\n\u00a0Enter to confirm · Esc to cancel", status.Waiting},
		{"claude permission ask",
			"Do you want to proceed?\n ❯ 1. Yes\n   2. No, and tell Claude what to do differently", status.Waiting},
		{"claude done with ghost suggestion in prompt",
			"✻ Cogitated for 13s\n────\n❯ count from 1 to 300", status.Finished},
		{"claude plain-text question (real capture)",
			"⏺ What color now, what color want?\n✻ Crunched for 9s\n────\n❯ \n────\n  ▎ ✧ /plan  enter plan mode", status.Waiting},
		{"claude old question, newer statement turn",
			"⏺ What color now?\n✻ Crunched for 9s\n  DONE\n✻ Worked for 10s\n────\n❯ \n────", status.Finished},
		{"claude interrupted turn (real capture)",
			"  221\n⎿  Interrupted · What should Claude do instead?\n────\n❯ \n────\n  ⏵⏵ bypass permissions on", status.Waiting},
		// 2026-07-26 real capture: background agents outlive the turn that
		// spawned them, and the wait line has the same shape as a turn-end
		// summary ("glyph word for digit"), so it must not read as finished.
		{"claude waiting on background agents (real capture)",
			"⏺ Security agent done. 2 left (logic, backend/API).\n✻ Waiting for 2 background agents to finish\n────\n❯ \n────\n  ⏵⏵ bypass permissions on", status.Working},
		{"claude waiting on background agents with hidden-message note (real capture)",
			"✻ Waiting for 1 background agent to finish · 13 messages hidden (/focus to show)\n────\n❯ \n────\n  ⏵⏵ bypass permissions on", status.Working},
		{"claude background wait after a completed turn (real capture)",
			"⏺ done\n✻ Worked for 8m 12s\n  Ran 5 agents\n✻ Waiting for 5 background agents to finish\n────\n❯ \n────", status.Working},
		{"claude background wait under a recap block",
			"✻ Waiting for 2 background agents to finish\n※ recap: goal was X; next is Y.\n────\n❯ \n────", status.Working},
		{"claude background wait superseded by a newer turn",
			"✻ Waiting for 2 background agents to finish\n⏺ all agents reported\n✻ Worked for 5s\n────\n❯ \n────", status.Finished},
		// 2026-11-11 real captures (Claude Code 2.1.322): an agent's report
		// wakes the main agent before the agent ends, so that turn prints no
		// summary, and the agent's own end prints only its finished line.
		{"claude one of two background agents finished (real capture)",
			"✻ Waiting for 2 background agents to finish\n› Message from @general-purpose (ctrl+o to expand)\n" +
				"● Agent A reported \"A done\".\n● Agent \"Run one sleep\" finished · 9s\n────\n❯ \n────\n" +
				"  -- INSERT -- ⏵⏵ auto mode on (shift+tab to cycle) · /tasks to see subagents\n  ● main\n" +
				"  ◯ general-purpose  Run three sleeps                                   22s · ↓ 29.7k tokens", status.Working},
		{"claude every background agent finished (real capture)",
			"● launched\n✻ Waiting for 1 background agent to finish\n› Message from @general-purpose (ctrl+o to expand)\n" +
				"● The background agent finished and reported \"bg done\". It ran the sleep 20 command three times.\n" +
				"● Agent \"Run three sleeps\" finished · 1m 7s\n" +
				"────\n❯ Is the agent done yet?\n────\n  -- INSERT -- ⏵⏵ auto mode on (shift+tab to cycle)", status.Idle},
		{"claude last of two background agents finished (real capture)",
			"✻ Waiting for 2 background agents to finish\n● Agent \"Run one sleep\" finished · 9s\n" +
				"● Agent B reported \"B done\".\n✻ Waiting for 1 background agent to finish\n" +
				"● Agent \"Run three sleeps\" finished · 1m 7s\n────\n❯ \n────", status.Idle},
		{"claude background agent finished, its workflow still running",
			"✻ Waiting for 1 background agent and 1 dynamic workflow to finish\n" +
				"● Agent \"Run 60s sleep\" finished · 1m 2s\n────\n❯ \n────", status.Working},
		// 2026-10-05 real captures (Claude Code 2.1.289): a dynamic workflow
		// outlives its turn the way a background agent does, and the wait
		// line names both when both are pending.
		{"claude waiting on a dynamic workflow (real capture)",
			"⏺ Workflow launched (task w9cwg31xe) — two agents are running the 100s sleep in parallel.\n✻ Waiting for 1 dynamic workflow to finish\n" +
				"────\n❯ check the workflow status\n────\n  ⏵⏵ bypass permissions on (shift+tab to cycle) · ← for agents\n" +
				"  ◯ parallel-sleep  ▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱  0/2 · 46s · ↓ 83.5k tokens", status.Working},
		{"claude waiting on a background agent and a dynamic workflow (real capture)",
			"⏺ Both launched: the workflow (task wbpbwxmd6) with two parallel 100s sleeps, and a background\n  agent running the 60s sleep.\n" +
				"✻ Waiting for 1 background agent and 1 dynamic workflow to finish\n────\n❯ \n────\n" +
				"  ⏵⏵ bypass permissions on (shift+tab to cycle) · ← for agents · ↓ to manage\n  ⏺ main\n" +
				"  ◯ general-purpose  Run 60s sleep                                         6s · ↓ 40.3k tokens\n" +
				"  ◯ parallel-sleep   ▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱  0/2 · 7s · ↓ 83.5k tokens", status.Working},
		{"claude dynamic workflow superseded by its completion turn (real capture)",
			"✻ Waiting for 1 dynamic workflow to finish\n⏺ Dynamic workflow \"Two agents in parallel each run a 100s sleep command and reply done\"\ncompleted · 1m 43s\n" +
				"⏺ The workflow finished: both agents ran the 100-second sleep and replied done (about 103\n  seconds total, confirming they ran in parallel).\n" +
				"✻ Churned for 1m 47s · done 20:48\n────\n❯ run it again with four agents\n────", status.Finished},
		// 2026-10-05 real capture (Claude Code 2.1.289): an MCP call that
		// runs past two minutes moves to the background, and its result
		// wakes the agent when it lands.
		{"claude turn end with a backgrounded MCP call (real capture)",
			"  Called slow\n⏺ The lookup moved to the background (task kxs68idfr); I'll get its result when it completes.\n" +
				"✻ Cooked for 2m 4s · done 20:50 · 1 MCP task still running\n────\n❯ \n────\n" +
				"  ⏵⏵ bypass permissions on · 1 MCP task · ← for agents · ↓ to manage", status.Working},
		{"claude turn end with an MCP call next to a background shell (real capture)",
			"  Called slow, ran 1 shell command\n⏺ The lookup moved to the background; I'll get its result when it completes.\n" +
				"✻ Brewed for 2m 5s · done 20:55 · 2 background tasks still running\n────\n❯ \n────\n" +
				"  ⏵⏵ bypass permissions on · 2 background tasks · ← for agents · ↓ to manage", status.Finished},
		// 2026-10-05 real captures in a 48-column pane, the preview width of an
		// 80-column terminal: the line wraps before the words that tell.
		{"claude wait line wrapped in a narrow pane (real capture)",
			"⏺ Workflow (two 90s sleepers) and the background\n  agent (50s sleeper) are both launched and\n  running.\n" +
				"✻ Waiting for 1 background agent and 1 dynamic\n  workflow to finish\n" +
				"────────────────────────────────────────────────\n❯ report when they all finish\n────────────────────────────────────────────────", status.Working},
		{"claude MCP turn end wrapped in a narrow pane (real capture)",
			"⏺ The lookup moved to the background and is\n  still running; I'll report its result when it\n  completes.\n" +
				"✻ Crunched for 11s · done 21:21 · 1 MCP task\n  still running\n" +
				"────────────────────────────────────────────────\n❯ \n────────────────────────────────────────────────", status.Working},
		// 2026-08-14 and 2026-09-24 real captures: a background shell or
		// monitor can outlive its use (a wait loop whose job already ended, a
		// dev server), so the turn that leaves one running has still ended,
		// and a question it ended on still waits.
		{"claude turn end with one background shell (real capture)",
			"⏺ ok\n✻ Worked for 3s · 1 shell still running\n────\n❯ \n────\n  ⏵⏵ bypass permissions on · 1 shell", status.Finished},
		{"claude turn end with two background shells (real capture)",
			"  Ran 2 shell commands\n⏺ ok\n✻ Cooked for 4s · 2 shells still running\n────\n❯ \n────\n  ⏵⏵ bypass permissions on · 2 shells", status.Finished},
		{"claude turn end with a shell and a monitor (real capture)",
			"⏺ ok\n✻ Worked for 8s · done 20:11 · 1 shell, 1 monitor still running\n────\n❯ \n────\n  ⏵⏵ auto mode on · 1 shell, 1 monitor · ← for agents · ↓ to manage", status.Finished},
		{"claude question with a stray background shell (real capture)",
			"⏺ The fix is in scratchpad/wt-fix, branch fix/549-claude-chrome-blocks, based on his commit. Should I push it as a second commit on his PR branch? He keeps his commit and credit, and a rebase-merge lands both.\n\n" +
				"✻ Churned for 27m 47s · done 19:17 · 12 messages hidden (/focus to show) · 1 shell still running\n\n────\n❯\u00a0\n────\n  ⏵⏵ bypass permissions on · 1 shell", status.Waiting},
		// 2026-08-14 real capture: transient banners render under the busy
		// line and say nothing about whether the work drained.
		{"claude background wait under a plugin banner (real capture)",
			"⏺ ok\n✻ Waiting for 1 background agent to finish · 1 message hidden (/focus to show)\n  Plugins updated: 7 plugins · Run /reload-plugins to apply\n────\n❯ \n────", status.Working},
		// 2026-08-15 real capture: a weekly/session limit lands above the
		// turn-end summary, so matchScope (text after that summary) never
		// sees it and the quiet turn would otherwise read as finished.
		{"claude weekly usage limit (real capture)",
			"  ⎿  You've hit your weekly limit · resets 1am (Asia/Jerusalem)\n" +
				"     /usage-credits to finish what you’re working on.\n\n" +
				"✻ Churned for 2h 0m 54s\n────\n❯ \n────", status.Errored},
		{"claude session limit (real capture)",
			"You've hit your session limit · resets 9pm (Asia/Jerusalem)\n" +
				"✻ Crunched for 9s\n────\n❯ \n────", status.Errored},
		{"claude old limit, newer finished turn",
			"  ⎿  You've hit your weekly limit · resets 1am (Asia/Jerusalem)\n" +
				"✻ Churned for 2h 0m 54s\n  All done now.\n✻ Worked for 5s\n────\n❯ \n────", status.Finished},
		{"claude old limit, later turn-end with no other content",
			"  ⎿  You've hit your weekly limit · resets 1am (Asia/Jerusalem)\n" +
				"✻ Churned for 2h 0m 54s\n✻ Worked for 5s\n────\n❯ \n────", status.Finished},
		{"claude streaming without spinner (real capture)",
			"  183\n  184\n────\n❯ \n────\n  ▎ ● Fable 5 ✦ medium", status.Idle},
		{"claude fresh start, typed unsubmitted",
			"Try \"fix the build\"\n❯ count from 1 to 300", status.Idle},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, _ := engine.Match("claude", tc.pane); got != tc.want {
				t.Fatalf("Match(%s) = %q want %q", tc.name, got, tc.want)
			}
		})
	}
}

func TestLongTurnAndMidLineQuestion(t *testing.T) {
	engine := engine(t)
	cases := []struct {
		name string
		pane string
		want string
	}{
		{"claude long duration with hidden-messages suffix (real capture)",
			"  Done, runtime-proven.\n✻ Crunched for 8m 48s · 6 messages hidden (/focus to show)\n────\n❯ \n────\n  ⏵⏵ bypass permissions on", status.Finished},
		{"claude question mid final line (real capture)",
			"  Approve commit? Then I'll redeploy to staging so you can feel it there.\n✻ Crunched for 8m 48s · 6 messages hidden (/focus to show)\n────\n❯ \n────\n  ⏵⏵ bypass permissions on", status.Waiting},
		{"claude statement after older mid-line question",
			"  Approve commit? ok.\n✻ Crunched for 8m 48s\n  Deployed. All done.\n✻ Worked for 12s\n────\n❯ \n────", status.Finished},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, _ := engine.Match("claude", tc.pane); got != tc.want {
				t.Fatalf("Match(%s) = %q want %q", tc.name, got, tc.want)
			}
		})
	}
}

func TestRealPaneEdgeCases(t *testing.T) {
	engine := engine(t)
	cases := []struct {
		name string
		pane string
		want string
	}{
		{"claude long spinner without esc hint (real capture)",
			"✽ Zigzagging… (3m 18s · ↓ 1.4k tokens · thought for 1s)\n────\n❯ ", status.Working},
		{"claude separator carrying hint text (real capture)",
			"  Approve commit? Then I'll redeploy to staging.\n✻ Crunched for 8m 48s · 6 messages hidden (/focus to show)\n\n──────────────────    /rc · focus\n❯ nice! works! BUT older prompt echo\n\n✻ Crunched for 2m 2s\n\n──────────────────\n❯ ", status.Finished},
		{"claude question with dec-graphics separator",
			"  Ship it now?\n✻ Crunched for 2m 2s\nqqqqqqqqqqqqqqqqqq\n❯ ", status.Waiting},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, _ := engine.Match("claude", tc.pane); got != tc.want {
				t.Fatalf("Match(%s) = %q want %q", tc.name, got, tc.want)
			}
		})
	}
}

func TestRecapBelowSummary(t *testing.T) {
	engine := engine(t)
	pane := "  All set on the twin box.\n" +
		"✻ Crunched for 1m 1s · 3 messages hidden (/focus to show)\n" +
		"※ recap: Setting up laptop-casting: twin box is done and proven, now deploying\n" +
		"  plus ports. (disable recaps in /config)\n" +
		"────\n❯ done, code is 431652\n────\n  ⏵⏵ bypass permissions on"
	if got, _ := engine.Match("claude", pane); got != status.Finished {
		t.Fatalf("recap below summary should still be finished, got %q", got)
	}
}

func TestQuotedSignalsDoNotTrigger(t *testing.T) {
	engine := engine(t)
	cases := []struct {
		name string
		pane string
		want string
	}{
		{"claude quoting spinner and esc text in a finished turn",
			"  The rule matches \"esc to interrupt\" in the pane.\n" +
				"  Example spinner: ✳ Drizzling… (6s · thinking)\n" +
				"  Menu sample:\n ❯ 1. Yes, I trust this folder\n Enter to confirm\n" +
				"✻ Crunched for 2m 2s\n────\n❯ \n────\n  ⏵⏵ bypass permissions on", status.Finished},
		{"claude quoting menu text then real question",
			"  We match \" ❯ 1.\" for dialogs. Should I apply it?\n" +
				"✻ Crunched for 1m 5s\n────\n❯ \n────", status.Waiting},
		{"claude real spinner during turn still working",
			"  old output\n✻ Crunched for 2m 2s\n  streaming new answer\n✳ Drizzling… (6s · thinking)\n────\n❯ ", status.Working},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, _ := engine.Match("claude", tc.pane); got != tc.want {
				t.Fatalf("Match(%s) = %q want %q", tc.name, got, tc.want)
			}
		})
	}
}

func TestMatchLegacyClaudeRuleOrderStillResolvesWaiting(t *testing.T) {
	engine := clitest.Engine(t, "claude", func() (config.CLI, error) {
		cli, err := CLI()
		cli.Rules = []config.Rule{
			{State: status.Working, Pattern: `(?m)^[✻✳✶✽✢·✦✧+*] \S+… \(`},
			{State: status.Working, Pattern: "esc to interrupt"},
			{State: status.Waiting, Pattern: "Enter to confirm"},
			{State: status.Waiting, Pattern: `(?m)^[ \x{A0}]*❯[ \x{A0}]+\d+\.`},
			{State: status.Errored, Pattern: `(?im)^\s*error:`},
		}
		return cli, err
	})

	// Include a prior turn and the input cutoff so the real Claude scope
	// settings narrow matching to the current mixed-signal turn.
	pane := "⏺ Previous turn\n✻ Worked for 1s\n" +
		"✶ Cooking… (2m 14s · esc to interrupt)\nDo you want to proceed?\n" +
		" ❯ 1. Yes\n   2. No, and tell Claude what to do differently\n❯ "
	if got, matched := engine.Match("claude", pane); got != status.Waiting || !matched {
		t.Fatalf("Match() = (%q, %t) want (%q, true)", got, matched, status.Waiting)
	}
}

// Reconstructs the mixed signals reported in issue #112: an unanswered
// approval dialog while Claude's active-turn hint remains visible.
func TestClaudeMixedApprovalPane(t *testing.T) {
	engine := engine(t)
	pane := "✶ Cooking… (2m 14s · esc to interrupt)\nDo you want to proceed?\n" +
		" ❯ 1. Yes\n   2. Yes, and don't ask again\n" +
		"   3. No, and tell Claude what to do differently"
	if got, matched := engine.Match("claude", pane); got != status.Waiting || !matched {
		t.Fatalf("Match() = (%q, %t) want (%q, true)", got, matched, status.Waiting)
	}
}

func TestClaudeEnterToConfirmOverridesWorking(t *testing.T) {
	engine := engine(t)
	pane := "✶ Cooking… (2m 14s · esc to interrupt)\n" +
		"Review the selected choice\nEnter to confirm · Esc to cancel"
	if got, matched := engine.Match("claude", pane); got != status.Waiting || !matched {
		t.Fatalf("Match() = (%q, %t) want (%q, true)", got, matched, status.Waiting)
	}
}

func TestClaudeNumberedInputDoesNotLookLikeDialog(t *testing.T) {
	engine := engine(t)
	pane := "✳ Drizzling… (6s · esc to interrupt)\n❯ 1. refactor the parser"
	if got, matched := engine.Match("claude", pane); got != status.Working || !matched {
		t.Fatalf("Match() = (%q, %t) want (%q, true)", got, matched, status.Working)
	}
}

// 2026-08-23 real capture: a numbered message the user already sent stays
// on screen above the composer wearing the same ❯ marker a dialog puts on
// its selected option, while the turn answering it is still running.
func TestClaudeSentNumberedMessageDoesNotLookLikeDialog(t *testing.T) {
	engine := engine(t)
	pane := "⏺ Say go on 1 and 2 and I will build the project.\n" +
		"✻ Brewed for 6m 49s · 9 messages hidden (/focus to show)\n\n" +
		"❯ 1. I think we should make a space for marketing & sales right? 2. lets\n" +
		"  create a local git? the other pane showed:\n\n" +
		"   ❯ 1. Yes\n     2. No\n   Enter to confirm · Esc to cancel\n\n" +
		"⏺ User message cut off mid-sentence; awaiting clarification\n" +
		"  ⎿  $ source ~/.profile 2>/dev/null\n\n" +
		"· Razzle-dazzling… (12m 25s · ↓ 30.1k tokens)\n\n" +
		"────\n❯ \n────\n  ⏵⏵ auto mode on (shift+tab to cycle)"
	if got, matched := engine.Match("claude", pane); got != status.Working || !matched {
		t.Fatalf("Match() = (%q, %t) want (%q, true)", got, matched, status.Working)
	}
	if hold := engine.TypingHold("claude", pane); hold != status.Working {
		t.Fatalf("TypingHold() = %q want %q", hold, status.Working)
	}
}

// 2026-11-03 real capture: a session editing these very rules shows the
// rule text in a diff above the composer, indented under its tool result.
// The unanchored rule read that diff as a live dialog, and a waiting pane
// verdict overrides the hook's working, so the row sat on waiting.
func TestClaudeQuotedDialogTextIsNotADialog(t *testing.T) {
	engine := engine(t)
	transcript := "● Update(internal/config/builtin.go)\n" +
		"  ⎿  Added 5 lines, removed 3 lines\n" +
		"      83  rules = [\n" +
		"      84 -  # selection dialogs (trust prompt, permission asks, questions) block on the user\n" +
		"      85 -  { state = \"waiting\", pattern = \"Enter to confirm\" },\n" +
		"      86 -  { state = \"waiting\", pattern = \"(?m)^[ \\\\x{A0}]*❯[ \\\\x{A0}]+\\\\d+\\\\.\" },\n" +
		"      87 +  { state = \"waiting\", pattern = \"(?m)^ ?Enter to confirm\" },\n\n" +
		"  Ran 1 shell command\n\n" +
		"❯ the current session is marked as \"waiting\" as well which is false\n\n" +
		"● That's a live stuck frame. Capturing this session's own pane now.\n\n"
	composer := "────\n❯ \n────\n  <project> ❯ Opus 5.5 (high) • 104k (10%)\n  -- INSERT -- ⏵⏵ auto mode on (shift+tab to cycle)\n"
	cases := []struct {
		name, pane, want string
	}{
		{"mid-turn", transcript + "✢ Hashing… (4m 31s · ↓ 16.6k tokens)\n\n" + composer, status.Working},
		{"short turn without a summary", transcript + composer, status.Idle},
		{"quoted menu option", "● A dialog draws:\n\n  ❯ 1. Yes\n    2. No\n\n" + composer, status.Idle},
	}
	for _, tc := range cases {
		if got, _ := engine.Match("claude", tc.pane); got != tc.want {
			t.Errorf("%s: Match() = %q want %q", tc.name, got, tc.want)
		}
	}
}

// 2026-08-23 real capture: claude's question dialog draws its selected
// option on the composer's own row, so the option sits at the cutoff and
// only the footer under it separates a dialog from a numbered draft.
func TestClaudeQuestionDialogWaits(t *testing.T) {
	engine := engine(t)
	pane := "✻ Churned for 38s\n\n" +
		"❯ use the AskUserQuestion tool to ask me tabs vs spaces\n\n" +
		"⏺ Tabs or spaces for indentation?\n" +
		"────\n ☐ Indent\n\nTabs or spaces for indentation?\n\n" +
		"❯ 1. Spaces\n     Fixed-width indent. Renders identical everywhere.\n" +
		"  2. Tabs\n     One tab per level.\n  3. Type something.\n" +
		"────\n  4. Chat about this\n\n" +
		"Enter to select · ↑/↓ to navigate · Esc to cancel\n"
	if got, matched := engine.Match("claude", pane); got != status.Waiting || !matched {
		t.Fatalf("Match() = (%q, %t) want (%q, true)", got, matched, status.Waiting)
	}
	if hold := engine.TypingHold("claude", pane); hold != status.Waiting {
		t.Fatalf("TypingHold() = %q want %q", hold, status.Waiting)
	}
}

// 2026-11-03 real captures, Claude Code 2.1.317 in vim mode: a message typed
// into a multi-select dialog's free-text row became its answer. That row
// prefixes the footer with the editor mode, and the Submit row and review
// screen draw no numbered selected option or no footer at all; only the tab
// bar a multi-select or multi-question dialog draws stays on every screen.
func TestClaudeQuestionDialogWaitsOnEveryRow(t *testing.T) {
	engine := engine(t)
	const head = "✻ Churned for 38s\n\n" +
		"❯ ask me which areas\n\n" +
		"────\n←  ☐ Areas  ✔ Submit  →\n\nWhich areas?\n\n"
	const options = "  1. [ ] Docs\n         Documentation files and written guides\n" +
		"  2. [ ] Tests\n         Test suites and test coverage\n" +
		"  3. [ ] CI\n         Continuous integration pipelines and config\n"
	const tail = "────\n  5. Chat about this\n\n"
	const insertFooter = "-- INSERT -- · Enter to select · ↑/↓ to navigate · ctrl+g to edit in Nvim\n"
	cases := []struct {
		name string
		pane string
	}{
		{"free-text row in insert mode", head + options +
			"❯ 4. [ ] Type something\n     Submit\n" + tail + insertFooter},
		{"free-text row holding a delivered message", head + options +
			"❯ 4. [✔] MSG-ONE line\n     Submit\n" + tail + insertFooter},
		{"submit row", head + options + "  4. [✔] hello there\n❯    Submit\n" + tail +
			"Enter to select · ↑/↓ to navigate · ctrl+g to edit in Nvim · Esc to cancel\n"},
		{"review screen", "✻ Churned for 38s\n\n❯ ask me which areas\n\n" +
			"────\n←  ☒ Areas  ✔ Submit  →\n\nReview your answers\n\n" +
			" ● Which areas?\n   → hello there\n\nReady to submit your answers?\n\n" +
			"❯ 1. Submit answers\n  2. Cancel\n"},
		{"single-select free-text row in insert mode", "✻ Churned for 38s\n\n" +
			"❯ ask me tabs vs spaces\n\n" +
			"────\n ☐ Indent\n\nTabs or spaces for indentation?\n\n" +
			"  1. Spaces\n     Fixed-width indent.\n  2. Tabs\n     One tab per level.\n" +
			"❯ 3. Type something.\n" + tail + insertFooter},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, matched := engine.Match("claude", tc.pane); got != status.Waiting || !matched {
				t.Fatalf("Match() = (%q, %t) want (%q, true)", got, matched, status.Waiting)
			}
			if hold := engine.TypingHold("claude", tc.pane); hold != status.Waiting {
				t.Fatalf("TypingHold() = %q want %q", hold, status.Waiting)
			}
		})
	}
}

func TestClaudeQuestionDialogReleasesAfterItCloses(t *testing.T) {
	engine := engine(t)
	const dialog = "❯ ask me which areas\n\n" +
		"────\n←  ☒ Areas  ✔ Submit  →\n\nWhich areas?\n\n" +
		"  1. [✔] Docs\n❯    Submit\n"
	const resting = "\n✻ Churned for 12s\n\n" +
		"────\n❯ \n────\n  ? for shortcuts\n"
	cases := []struct {
		name string
		pane string
	}{
		{"old tab bar above a finished turn", "✻ Churned for 38s\n\n" + dialog + resting},
		{"answered dialog then a resting prompt", "✻ Churned for 38s\n\n" + dialog +
			"\n● User answered Claude's questions:\n  ⎿  · Which areas? → Docs\n" + resting},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if hold := engine.TypingHold("claude", tc.pane); hold != "" {
				t.Fatalf("TypingHold() = %q want no hold", hold)
			}
		})
	}
}

// Only the newest turn counts: an interrupt above the newest prompt echo
// belongs to a turn the user already moved on from.
func TestClaudeInterruptedReadsTheNewestTurn(t *testing.T) {
	engine := engine(t)
	cut := "❯ Run the Bash command: touch a.txt\n  Ran 1 shell command\n" +
		"  ⎿  Interrupted · What should Claude do instead?\n✻ Baked for 1s · done 22:19\n"
	composer := "────\n❯ \n────"
	for _, tc := range []struct {
		name string
		pane string
		want bool
	}{
		{"interrupted", cut + composer, true},
		{"declined question", "❯ Ask me a color.\n● User declined to answer questions\n✻ Cogitated for 1s\n" + composer, true},
		{"a newer turn", cut + "❯ Try again\n● Done.\n✻ Worked for 2s\n" + composer, false},
	} {
		if got := engine.Interrupted("claude", tc.pane); got != tc.want {
			t.Errorf("%s: Interrupted = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// The inbox gate asks RuleMatch rather than Match so it can tell a dialog
// drawn over the input line from a session resting on a question. Both of
// the fallbacks Match layers on top would pin that gate shut: a question
// left on screen reads as waiting, and a background wait as working, so a
// resting session would never be handed the message queued for it.
func TestRuleMatchLeavesTheFallbacksToMatch(t *testing.T) {
	engine := engine(t)
	cases := []struct {
		name  string
		tool  string
		pane  string
		match string
		rule  string
	}{
		{"a question left at a resting prompt", "claude",
			"⏺ What color now, what color want?\n✻ Crunched for 9s\n────\n❯ \n────\n  ▎ ✧ /plan  enter plan mode",
			status.Waiting, ""},
		{"a background wait outliving its turn", "claude",
			"⏺ Security agent done. 2 left (logic, backend/API).\n✻ Waiting for 2 background agents to finish\n────\n❯ \n────\n  ⏵⏵ bypass permissions on",
			status.Working, ""},
		{"a tool nobody configured", "ghost", "anything", status.Idle, ""},
		{"an approval dialog, which is what a rule is for", "claude",
			"Do you want to proceed?\n ❯ 1. Yes\n   2. No, and tell Claude what to do differently",
			status.Waiting, status.Waiting},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, _ := engine.Match(tc.tool, tc.pane); got != tc.match {
				t.Fatalf("Match = %q, want %q", got, tc.match)
			}
			got, matched := engine.RuleMatch(tc.tool, tc.pane)
			if got != tc.rule || matched != (tc.rule != "") {
				t.Fatalf("RuleMatch = (%q, %t), want (%q, %t)", got, matched, tc.rule, tc.rule != "")
			}
		})
	}
}

// InputDraft reads what the user has typed after the composer marker, and
// refuses the placeholder wording a composer paints on its empty row.
func TestInputDraft(t *testing.T) {
	engine := engine(t)
	if draft, ok := engine.InputDraft("claude", "● Done.\n\n❯ fix the flaky test"); !ok || draft != "fix the flaky test" {
		t.Fatalf("claude draft = %q ok=%v", draft, ok)
	}
	if _, ok := engine.InputDraft("claude", "● Done.\n\n❯ "); ok {
		t.Fatal("empty composer should carry no draft")
	}
	for _, placeholder := range []string{
		"Press up to edit queued messages",
		"Press up to edit queued messages, Enter to send them immediately",
		"Press up to select a queued message to edit, or Enter to send them now",
		"Press up to select a queued message, then Enter to edit it",
	} {
		if _, ok := engine.InputDraft("claude", "● Done.\n\n❯ "+placeholder); ok {
			t.Fatalf("the queued composer's placeholder %q should not read as a draft", placeholder)
		}
	}
}

// Rows shaped as tmux captures them with escapes: a pen is written where it
// changes, so the row above the composer's can set the pen it starts in.
// The composer rows are the ones Claude Code was captured drawing. Nothing
// reads the caret's column, so a hint with the caret after it, as a redraw
// caught part way through leaves it, reads the same.
func TestComposerTellsADraftFromTheHint(t *testing.T) {
	engine := engine(t)
	const faint, reset = "\x1b[2m", "\x1b[0m"
	rule := strings.Repeat("─", 40)
	cases := []struct {
		name   string
		styled []string
		caretY int
		want   bool
	}{
		{"claude faint hint", []string{"\x1b[38;5;244m" + rule, "\x1b[39m❯\u00a0" + faint + `Try "fix lint errors"` + reset}, 1, false},
		{"claude faint suggestion in other words", []string{rule, "❯\u00a0" + faint + "run the tests again" + reset}, 1, false},
		{"claude draft", []string{"\x1b[38;5;244m" + rule, "\x1b[39m❯\u00a0fix the login bug"}, 1, true},
		{"claude collapsed paste", []string{rule, "\x1b[39m❯\u00a0[Pasted text #1 +6 lines]"}, 1, true},
		{"claude faint pen carried from the row above", []string{faint + rule, "❯\u00a0" + `Try "fix lint errors"` + reset}, 1, false},
		{"claude draft whose pen the row above reset", []string{faint + rule + reset, "❯\u00a0fix the login bug"}, 1, true},
		{"claude opening example with no pens, as under NO_COLOR", []string{rule, "❯\u00a0" + `Try "fix lint errors"`}, 1, false},
		{"claude draft with no pens", []string{rule, "❯\u00a0fix the login bug"}, 1, true},
		{"claude bare marker", []string{faint + rule + reset, "❯\u00a0"}, 1, false},
		{"claude shell mode, whose row carries no prompt marker and is not read", []string{rule, "!\u00a0ls", rule}, 1, false},
		{"caret below the captured rows of an empty composer", []string{rule, "❯\u00a0"}, 5, false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := status.ComposerHoldsDraft(engine, "claude", strings.Join(test.styled, "\n"), test.caretY); got != test.want {
				t.Fatalf("composer holds a draft = %v, want %v", got, test.want)
			}
		})
	}
}

// LastMessage quotes the agent's last message from its beginning, not its
// frame or its tail: the message_start marker finds where the reply began,
// its lines flatten into one, and the input box, shortcut hints, spinner
// rows and turn summaries are all stepped over. A pane that is nothing but
// frame yields an empty quote, and a tool without box rules reports it
// cannot tell at all.
func TestLastMessage(t *testing.T) {
	engine := engine(t)
	pane := "● Ran the suite.\n" +
		"\n" +
		"● Done. The fix is in auth.go.\n" +
		"  Two tests were touched.\n" +
		"\n" +
		"✻ Cerebrating… (4s · esc to interrupt)\n" +
		"\n" +
		"❯ \n" +
		"  ? for shortcuts"
	line, anchored, ok := engine.LastMessage("claude", pane)
	if !ok || !anchored {
		t.Fatal("claude has an activity cutoff, ok should be true")
	}
	if line != "Done. The fix is in auth.go. Two tests were touched." {
		t.Fatalf("LastMessage = %q, want the last message from its start", line)
	}

	// Current Claude Code bullets replies with ⏺, and prints notices (a
	// plugin banner) after the turn summary; the quote starts at the
	// bullet and stops at the summary, from a real v2.1.240 pane shape.
	realPane := "❯ Reply with exactly this sentence and nothing else: The quick banana ate seventeen kayaks today.\n" +
		"\n" +
		"⏺ The quick banana ate seventeen kayaks today.\n" +
		"\n" +
		"✻ Crunched for 3s\n" +
		"──────────────────────────────\n" +
		"Plugins updated: 7 plugins · Run /reload-plugins to apply\n" +
		"❯ \n" +
		"──────────────────────────────"
	line, anchored, ok = engine.LastMessage("claude", realPane)
	if !ok || !anchored || line != "The quick banana ate seventeen kayaks today." {
		t.Fatalf("real pane quote = %q ok=%v, want the reply alone", line, ok)
	}

	if line, _, ok = engine.LastMessage("claude", "✻ Musing… (2s · esc to interrupt)\n\n❯ "); !ok || line != "" {
		t.Fatalf("frame-only pane: line=%q ok=%v, want empty and true", line, ok)
	}

	if _, _, ok = engine.LastMessage("no-such-tool", pane); ok {
		t.Fatal("unknown tool should report it cannot tell")
	}
	if _, _, ok = engine.LastMessage("claude", "just text, no input box"); ok {
		t.Fatal("pane without the cutoff should report it cannot tell")
	}
}

// An open question dialog draws its question where the reply would be,
// with no message of its own, so the newest message above it belongs to an
// earlier turn. Frame from a live Claude Code v2.1.281 session.
func TestLastMessageQuotesAnOpenDialogsQuestion(t *testing.T) {
	engine := engine(t)
	above := "⏺ Tea, good choice.\n" +
		"\n" +
		"✻ Brewed for 1s · done 12:59 AM\n" +
		"\n" +
		"❯ Use the AskUserQuestion tool right away to ask me whether I prefer cats or dogs. Nothing else.\n" +
		"  ⎿  8 skills available\n" +
		"────────────\n" +
		" ☐ Pet pref\n" +
		"\n" +
		"Do you prefer cats or dogs?\n" +
		"\n"
	below := "  3. Type something.\n" +
		"────────────\n" +
		"  4. Chat about this\n" +
		"\n" +
		"Enter to select · ↑/↓ to navigate · Esc to cancel"
	for name, pane := range map[string]string{
		"first option selected":  above + "❯ 1. Cats\n     You prefer cats\n  2. Dogs\n     You prefer dogs\n" + below,
		"second option selected": above + "  1. Cats\n     You prefer cats\n❯ 2. Dogs\n     You prefer dogs\n" + below,
		"option under the rule":  above + "  1. Cats\n     You prefer cats\n  2. Dogs\n     You prefer dogs\n  3. Type something.\n────────────\n❯ 4. Chat about this\n\nEnter to select · ↑/↓ to navigate · Esc to cancel",
	} {
		quote, anchored, _ := engine.LastMessage("claude", pane)
		if !anchored || quote != "Do you prefer cats or dogs?" {
			t.Fatalf("%s: quote = %q anchored=%v, want the dialog's question", name, quote, anchored)
		}
	}
}

// A permission ask replaces the composer, and its selected option sits one
// column in, so the prompt echo above is the newest cutoff and the question
// is below it. Frame from a live Claude Code session on 2026-10-10.
func TestLastMessageQuotesAPermissionAsk(t *testing.T) {
	engine := engine(t)
	pane := "⏺ Ran. Exit clean, no output (headers discarded to /dev/null as requested).\n" +
		"\n" +
		"✻ Crunched for 8s · done 23:37\n" +
		"\n" +
		"❯ Use the Write tool to create the file /etc/amhk-probe.txt containing hi. Use no other tool.\n" +
		"\n" +
		"  Writing /etc/amhk-probe.txt\n" +
		"────────────\n" +
		" Create file\n" +
		" ../../../../../../../../etc/amhk-probe.txt\n" +
		"╌╌╌╌╌╌╌╌╌╌╌╌\n" +
		"  1 hi\n" +
		"╌╌╌╌╌╌╌╌╌╌╌╌\n" +
		"\n" +
		" Do you want to create amhk-probe.txt?\n" +
		" ❯ 1. Yes\n" +
		"   2. Yes, and switch to accept edits (auto-approve file edits and common file commands) for this session\n" +
		"   3. No\n" +
		"\n" +
		" Esc to cancel · Tab to amend\n"
	quote, anchored, ok := engine.LastMessage("claude", pane)
	if !ok || !anchored || quote != "Do you want to create amhk-probe.txt?" {
		t.Fatalf("quote = %q anchored=%v ok=%v, want the permission ask", quote, anchored, ok)
	}
}

// The trust dialog opens before any composer exists, so there is no
// cutoff to read a region from; the question still has to be the quote.
// Frame from a live Claude Code session on 2026-10-10.
func TestLastMessageQuotesTheTrustDialogsQuestion(t *testing.T) {
	engine := engine(t)
	pane := "────────────\n" +
		" Accessing workspace:\n" +
		" /private/tmp/amnb1/work\n" +
		" Quick safety check: Is this a project you created or one you trust? (Like your own code, a well-known open source project, or work from\n" +
		" your team). If not, take a moment to review what's in this folder first.\n" +
		" Claude Code'll be able to read, edit, and execute files here.\n" +
		" Security guide\n" +
		" ❯ No, exit\n" +
		"   Yes, I trust this folder\n" +
		" Enter to confirm · Esc to cancel\n"
	quote, anchored, ok := engine.LastMessage("claude", pane)
	if !ok || !anchored || quote != "Is this a project you created or one you trust?" {
		t.Fatalf("quote = %q anchored=%v ok=%v, want the trust question", quote, anchored, ok)
	}
}

// A permission question wider than the pane wraps before its question
// mark, on rows that are not drawn in a box. The quote is the whole
// question.
func TestLastMessageJoinsWrappedQuestions(t *testing.T) {
	engine := engine(t)
	t.Run("unboxed claude permission", func(t *testing.T) {
		pane := "⏺ The file is ready.\n" +
			"\n" +
			"❯ Use the Write tool to create a file with a very long name.\n" +
			"\n" +
			" Do you want to create a file whose name is far too long to\n" +
			" fit before the question mark?\n" +
			" ❯ 1. Yes\n" +
			"   2. No\n"
		quote, anchored, ok := engine.LastMessage("claude", pane)
		want := "Do you want to create a file whose name is far too long to fit before the question mark?"
		if !ok || !anchored || quote != want {
			t.Fatalf("quote = %q anchored=%v ok=%v, want the wrapped permission question", quote, anchored, ok)
		}
	})
}

// LastUserEcho reads the newest prompt the transcript echoes; a pane whose
// reply scrolled the bullet away reports an unanchored LastMessage, which
// is the caller's cue to capture deeper.
func TestLastUserEchoAndScrolledMarker(t *testing.T) {
	engine := engine(t)
	pane := "❯ first prompt\n" +
		"⏺ First reply.\n" +
		"❯ second prompt goes here\n" +
		"⏺ Second reply.\n" +
		"❯ "
	echoed, ok := engine.LastUserEcho("claude", pane)
	if !ok || echoed != "second prompt goes here" {
		t.Fatalf("LastUserEcho = %q ok=%v, want the newest echoed prompt", echoed, ok)
	}

	scrolled := "tail of a reply that scrolled its bullet away.\n\n❯ "
	line, anchored, ok := engine.LastMessage("claude", scrolled)
	if !ok || anchored {
		t.Fatalf("scrolled pane: anchored=%v ok=%v, want unanchored", anchored, ok)
	}
	if line != "tail of a reply that scrolled its bullet away." {
		t.Fatalf("scrolled fallback = %q", line)
	}

	running := "  Running python3 -c \"import time; time.sleep(25); print(1)\"\n\n"
	composer := "\n\n────────────\n❯ "
	type frame struct {
		name, pane, want string
		anchored         bool
	}
	frames := []frame{
		{"queued dialog", "⏺ Red or blue?\n\n❯ Also tell me a fun fact about tmux after that.\n────────────\n ☐ Color\n\nRed or blue?\n\n❯ 1. Red\n     Red\n  2. Blue", "Red or blue?", true},
		{"bullet-less dialog", "  Cat or dog?\n────────────\n ☐ Pet pref\n\nCat or dog?\n\n❯ 1. Cat", "Cat or dog?", false},
		{"queued running turn", "  Running python3 -c 'time.sleep(30)' (ctrl+b ctrl+b (twice) to run in background)\n❯ Run this exact shell command once, then continue.\n  ctrl+x ctrl+s to send now\n✻ Razzmatazz… (1m 25s · ↓ 147 tokens)\n\n❯ Press up to edit queued messages", "Running python3 -c 'time.sleep(30)' (ctrl+b ctrl+b (twice) to run in background)", false},
		{"wrapped queued message", running + "❯ Also, after that finishes, tell me in one plain sentence what a terminal multiplexer is, keeping it short and simple, and please do not use any\n  tools at all for this follow-up question, thanks a lot.\n  ctrl+x ctrl+s to send now\n\n✳ Scurrying… (25s · ↓ 98 tokens)\n\n────────────\n❯ Press up to edit queued messages", "Running python3 -c \"import time; time.sleep(25); print(1)\"", false},
		{"nothing said yet", "\n ▐▛███▛█   Claude Code v2.1.281\n▝▜██████▀  Sonnet 5 with medium effort · Claude Max\n  ▝▝ ▝▝    /home/dev/project · /rc\n\n❯ Use the AskUserQuestion tool right away to ask me whether I prefer red or blue. Nothing else.\n\n❯ Also tell me a fun fact about tmux after that.\n\n✶ Galloping… (running UserPromptSubmit hooks… 0/3 · 1s)\n" + strings.Repeat(" ", 130) + "◐ medium · /effort\n────────────\n❯ Press up to edit queued messages", "", false},
		{"badge over a typed prompt", "\n ▐▛███▛█   Claude Code v2.1.281\n▝▜██████▀  Sonnet 5 with medium effort · Claude Max\n  ▝▝ ▝▝    /home/dev/project · /rc\n\n" + strings.Repeat(" ", 130) + "◐ medium · /effort\n────────────\n❯ Use the AskUserQuestion tool right away to ask me which pet I prefer, cat or dog. Nothing else.", "", false},
	}
	for _, notice := range []string{
		strings.Repeat(" ", 130) + "◐ medium · /effort",
		strings.Repeat(" ", 48) + "tmux focus-events off · add 'set -g focus-events on' to ~/.tmux.conf and reattach for focus tracking",
		strings.Repeat(" ", 72) + "You've used 78% of your weekly limit · resets Sep 26 at 1am (Asia/Jerusalem)",
		"  ⎿  Tip: Using a Slack MCP? With Claude Tag you can @Claude directly in Slack — run /install-slack-app or share claude.com/product/tag with your org\n     owner",
	} {
		frames = append(frames, frame{"notice under the spinner: " + strings.TrimSpace(notice), running + "✽ Scurrying… (17s · ↓ 98 tokens)\n" + notice + composer, "Running python3 -c \"import time; time.sleep(25); print(1)\"", false})
	}
	for _, f := range frames {
		line, anchored, ok := engine.LastMessage("claude", f.pane)
		if !ok || anchored != f.anchored || line != f.want {
			t.Fatalf("%s: line=%q anchored=%v ok=%v, want %q anchored=%v", f.name, line, anchored, ok, f.want, f.anchored)
		}
	}
	if !engine.HasMessageStart("claude") {
		t.Fatal("HasMessageStart should be true for claude")
	}
	if echoed, ok := engine.LastUserEcho("claude", "⏺ Only replies here.\n❯ "); !ok || echoed != "" {
		t.Fatalf("echoless pane: echo=%q ok=%v, want empty and true", echoed, ok)
	}
}

func TestAwaitsReply(t *testing.T) {
	if !engine(t).AwaitsReply("claude", "❯ fix the bug\n⏺ done\n❯ ") {
		t.Error("reply before its turn summary: AwaitsReply = false, want true")
	}
}

// FullTurnText keeps every marker-led paragraph of the turn, where
// LastMessage anchors to only the newest one.
func TestFullTurnText(t *testing.T) {
	engine := engine(t)
	pane := "❯ Reply with exactly this sentence and nothing else: some prompt text\n" +
		"⏺ First paragraph about the topic.\n" +
		"  continued content of first paragraph.\n" +
		"\n" +
		"\n" +
		"⏺ Second paragraph, a different topic.\n" +
		"\n" +
		"⏺ Third and final paragraph.\n" +
		"\n" +
		"✻ Crunched for 3s\n" +
		"────────────────────\n" +
		"❯ "
	want := "⏺ First paragraph about the topic.\n" +
		"  continued content of first paragraph.\n" +
		"\n" +
		"⏺ Second paragraph, a different topic.\n" +
		"\n" +
		"⏺ Third and final paragraph."
	text, _, ok := engine.FullTurnText("claude", pane)
	if !ok {
		t.Fatal("claude has an activity cutoff, ok should be true")
	}
	if text != want {
		t.Fatalf("FullTurnText =\n%q\nwant\n%q", text, want)
	}
	if line, _, _ := engine.LastMessage("claude", pane); line != "Third and final paragraph." {
		t.Fatalf("LastMessage = %q, want only the newest paragraph", line)
	}

	if text, _, _ := engine.FullTurnText("claude", "❯ the only question\n❯ "); text != "" {
		t.Fatalf("a prompt with no answer yet = %q, want empty", text)
	}
	if _, _, ok := engine.FullTurnText("no-such-tool", pane); ok {
		t.Fatal("unknown tool should report it cannot tell")
	}
	if _, _, ok := engine.FullTurnText("claude", "just text, no input box"); ok {
		t.Fatal("pane without the cutoff should report it cannot tell")
	}
}

// A pane holding two exchanges yields only the newest one's prose.
func TestFullTurnTextStopsAtPreviousTurn(t *testing.T) {
	engine := engine(t)
	pane := "❯ first prompt\n" +
		"⏺ first answer\n" +
		"✻ Crunched for 1s\n" +
		"❯ second prompt\n" +
		"⏺ second answer\n" +
		"✻ Crunched for 2s\n" +
		"❯ "
	text, _, ok := engine.FullTurnText("claude", pane)
	if !ok {
		t.Fatal("ok should be true")
	}
	if text != "⏺ second answer" {
		t.Fatalf("FullTurnText = %q, want only the newest turn", text)
	}
}

// A prompt long enough to wrap echoes over several rows, but user_echo
// only matches the first: the reply's own marker is what opens the turn.
// Tool result rows are not prose, and a notice printed under the turn-end
// summary is past the reply entirely.
func TestFullTurnTextDropsPromptTailAndToolRows(t *testing.T) {
	engine := engine(t)
	pane := "❯ a prompt long enough that the composer wrapped it onto\n" +
		"  a second row and then a third row as well\n" +
		"⏺ Read(internal/status/status.go)\n" +
		"  ⎿  Read 120 lines\n" +
		"⏺ The answer itself.\n" +
		"✻ Crunched for 3s\n" +
		"✔ Update installed · Restart to update\n" +
		"❯ "
	want := "⏺ Read(internal/status/status.go)\n" +
		"⏺ The answer itself."
	text, _, ok := engine.FullTurnText("claude", pane)
	if !ok {
		t.Fatal("ok should be true")
	}
	if text != want {
		t.Fatalf("FullTurnText =\n%q\nwant\n%q", text, want)
	}
}

// Claude prints a "new task?" nudge above the composer once context use
// runs high. It is chrome, and belongs to no turn.
func TestFullTurnTextDropsComposerHint(t *testing.T) {
	engine := engine(t)
	pane := "❯ a prompt\n" +
		"⏺ The answer.\n" +
		"                          new task? /clear to save 421.3k tokens\n" +
		"❯ "
	text, _, ok := engine.FullTurnText("claude", pane)
	if !ok {
		t.Fatal("ok should be true")
	}
	if text != "⏺ The answer." {
		t.Fatalf("FullTurnText = %q, want the nudge dropped", text)
	}
}

// Not every reply opens on a message_start marker: a turn can render as
// plain unmarked prose, and dropping it as prompt tail would copy nothing.
func TestFullTurnTextKeepsUnmarkedReply(t *testing.T) {
	engine := engine(t)
	pane := "❯ a prompt\n" +
		"Regression test. Some unmarked prose.\n" +
		"  its own wrapped continuation row.\n" +
		"\n" +
		"Docs. A second unmarked paragraph.\n" +
		"✻ Baked for 1m 33s\n" +
		"❯ "
	want := "Regression test. Some unmarked prose.\n" +
		"  its own wrapped continuation row.\n" +
		"\n" +
		"Docs. A second unmarked paragraph."
	text, _, ok := engine.FullTurnText("claude", pane)
	if !ok {
		t.Fatal("ok should be true")
	}
	if text != want {
		t.Fatalf("FullTurnText =\n%q\nwant\n%q", text, want)
	}
}

// A reply taller than the capture has no prompt above it, so the region
// opens mid-reply and every row of it is content.
func TestFullTurnTextKeepsReplyThatOutrunsTheCapture(t *testing.T) {
	engine := engine(t)
	pane := "  a wrapped row of the reply, its marker scrolled away.\n" +
		"⏺ A later paragraph of the same reply.\n" +
		"✻ Crunched for 9s\n" +
		"❯ "
	want := "  a wrapped row of the reply, its marker scrolled away.\n" +
		"⏺ A later paragraph of the same reply."
	text, _, ok := engine.FullTurnText("claude", pane)
	if !ok {
		t.Fatal("ok should be true")
	}
	if text != want {
		t.Fatalf("FullTurnText =\n%q\nwant\n%q", text, want)
	}
}

// A table's rows open on the same box-drawing characters a tool result is
// drawn under, and they are content: only claude's own ⎿ marks a result.
func TestFullTurnTextKeepsTableRows(t *testing.T) {
	engine := engine(t)
	pane := "❯ a prompt\n" +
		"⏺ Here is the table.\n" +
		"  ┌───────┬───────┐\n" +
		"  │ Raw   │ Under │\n" +
		"  ├───────┼───────┤\n" +
		"  │ 0.50  │ 23.00 │\n" +
		"  └───────┴───────┘\n" +
		"  ⎿  Read 120 lines\n" +
		"❯ "
	want := "⏺ Here is the table.\n" +
		"  ┌───────┬───────┐\n" +
		"  │ Raw   │ Under │\n" +
		"  ├───────┼───────┤\n" +
		"  │ 0.50  │ 23.00 │\n" +
		"  └───────┴───────┘"
	text, _, ok := engine.FullTurnText("claude", pane)
	if !ok {
		t.Fatal("ok should be true")
	}
	if text != want {
		t.Fatalf("FullTurnText =\n%q\nwant\n%q", text, want)
	}
}

func TestFullTurnTextBounds(t *testing.T) {
	engine := engine(t)
	cases := []struct {
		name, pane, want string
	}{
		{
			name: "claude falls back to the previous summary with no prompt in frame",
			pane: "⏺ The answer to a question that scrolled away.\n" +
				"✻ Crunched for 1s\n" +
				"⏺ The answer we want.\n" +
				"✻ Crunched for 2s\n" +
				"❯ ",
			want: "⏺ The answer we want.",
		},
		{
			name: "claude drops a tool result with the rows it wrapped onto",
			pane: "❯ a prompt\n" +
				"⏺ Read(file.go)\n" +
				"  ⎿  Read 120 lines\n" +
				"     line two of the result\n" +
				"     line three of the result\n" +
				"⏺ The answer.\n" +
				"✻ Crunched for 1s\n" +
				"❯ ",
			want: "⏺ Read(file.go)\n⏺ The answer.",
		},
		{
			name: "a result row under the last summary is not content",
			pane: "⏺ answer one\n" +
				"✻ Crunched for 1s\n" +
				"⏺ the answer we want\n" +
				"✻ Crunched for 2s\n" +
				"  ⎿  a result row drawn under the summary\n" +
				"❯ ",
			want: "⏺ the answer we want",
		},
		{
			name: "an unmarked indented reply beats a notice below the summary",
			pane: "❯ a prompt\n" +
				"  an indented unmarked reply row\n" +
				"✻ Crunched for 1s\n" +
				"A left-aligned notice printed after the turn\n" +
				"❯ ",
			want: "  an indented unmarked reply row",
		},
		{
			name: "a follow-up sent mid-read falls back to the answer above",
			pane: "❯ the real question\n" +
				"⏺ The answer the user is reading.\n" +
				"  a second row of it.\n" +
				"✻ Crunched for 12s\n" +
				"❯ a follow-up typed while it was working\n" +
				"❯ ",
			want: "⏺ The answer the user is reading.\n  a second row of it.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text, _, ok := engine.FullTurnText("claude", tc.pane)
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
			pane = "❯ original question\n⏺ Previous answer.\n✻ Crunched for 1s\n" + pending
			want = "⏺ Previous answer."
		}
		if got, _, ok := engine.FullTurnText("claude", pane); !ok || got != want {
			t.Fatalf("answered=%v: copied %q, ok=%v; want %q", answered, got, ok, want)
		}
	}
}

func TestFullTurnTextResultWithBlankLine(t *testing.T) {
	pane := "❯ question\n" +
		"⏺ Read(file.go)\n" +
		"  ⎿ first output line\n" +
		"\n" +
		"    second output line\n" +
		"⏺ Answer.\n" +
		"  reply continuation\n" +
		"❯ "
	want := "⏺ Read(file.go)\n\n⏺ Answer.\n  reply continuation"
	if got, _, ok := engine(t).FullTurnText("claude", pane); !ok || got != want {
		t.Fatalf("copied %q, ok=%v; want %q", got, ok, want)
	}
}

func TestPlainPaneLeavesOutTheComposerHint(t *testing.T) {
	engine := engine(t)
	const faint, reset = "\x1b[2m", "\x1b[0m"
	rule := strings.Repeat("─", 40)
	below := 99
	clitest.WantPlainPane(t, engine, "claude", "claude suggestion", []string{"❯ sent", rule, "❯\u00a0" + faint + "push the dotfiles commit" + reset, rule, "  footer"}, 2, []string{"❯ sent", rule, "❯", rule, "  footer"})
	clitest.WantPlainPane(t, engine, "claude", "claude suggestion in a stopped screen, which has no caret", []string{rule, "❯\u00a0" + faint + "push the dotfiles commit" + reset, rule, "  footer"}, below, []string{rule, "❯", rule, "  footer"})
	clitest.WantPlainPane(t, engine, "claude", "claude draft", []string{rule, "❯\u00a0push the dotfiles commit", rule}, 1, []string{rule, "❯\u00a0push the dotfiles commit", rule})
	clitest.WantPlainPane(t, engine, "claude", "claude line sent and not answered yet", []string{"❯ " + faint + "push it" + reset, "", ""}, 2, []string{"❯ push it", "", ""})
	clitest.WantPlainPane(t, engine, "claude", "claude sent prompt above output, with no composer", []string{"❯ " + faint + "push it" + reset, "", "⏺ Done."}, below, []string{"❯ push it", "", "⏺ Done."})
	clitest.WantPlainPane(t, engine, "claude", "claude sent prompt above output, caret parked on a blank row", []string{"❯ " + faint + "push it" + reset, "", "  ⏺ Done.", "", ""}, 4, []string{"❯ push it", "", "  ⏺ Done.", "", ""})
}

// The frames keep their escapes: Claude Code 2.1.357 with its hint in an
// empty composer, and with a line typed there.
func TestPlainPaneOfTheCapturedClaudeComposer(t *testing.T) {
	engine := engine(t)
	for frame, composer := range map[string]string{"hint.txt": "❯", "draft.txt": "❯\u00a0fix the login bug"} {
		t.Run(frame, func(t *testing.T) {
			styled := strings.TrimRight(clitest.Pane(t, "2.1.357/"+frame), "\n")
			// The composer sits between its rule and the rule and footer under it.
			caretY := strings.Count(styled, "\n") - 2
			rows := strings.Split(status.WithoutComposerHint(engine, "claude", styled, caretY), "\n")
			if rows[caretY] != composer {
				t.Fatalf("composer row = %q, want %q", rows[caretY], composer)
			}
		})
	}
}

func TestResumeNoticeBelowSummary(t *testing.T) {
	engine := engine(t)
	below := "\n\n✻ Crunched for 1m 1s\n\n" +
		"∷ Remote Control doesn’t show this conversation’s earlier messages on your other devices, because they\n" +
		"  may be from a different account or organization.\n────\n❯ \n────"
	for reply, want := range map[string]string{"⏺ Shall I go on?": status.Waiting, "⏺ All set.": status.Finished} {
		if got, _ := engine.Match("claude", reply+below); got != want {
			t.Errorf("%q above the notice = %q, want %q", reply, got, want)
		}
	}
}

// A note owns its row and the indented rows under it, so a turn below the
// notes of a usage limit is newer than the limit. Rows as Claude Code
// 2.1.357 lays them out, with made-up text.
func TestTurnBelowTrailingNotes(t *testing.T) {
	engine := engine(t)
	limit := "❯ Move the files.\n  ⎿  You've hit your 5-hour limit · resets 11pm (Australia/Melbourne)\n" +
		"     /upgrade or /usage-credits to finish what you’re working on.\n\n"
	notes := "∷ Usage limit reached · set to continue automatically at 11pm\n\n" +
		"∷ Automatic continue stopped · your login changed or ended · send a prompt to continue\n\n"
	recap := "※ recap: Moving the files; next is the\n  commit. (disable recaps in /config)\n\n"
	resumed := "❯ continue\n  ⎿  9 skills available\n\n∷ Claude can't use thinking from another organization\n" +
		"  Claude's earlier thinking was written while you were signed in to another\n  organization.\n\n"
	composer := "────\n❯ \n────"
	for _, tc := range []struct{ name, pane, want string }{
		{"limit with only notes below", limit + notes, status.Errored},
		{"limit with its summary and a recap below", limit + "✻ Baked for 9s\n\n" + recap, status.Errored},
		{"question after the limit", limit + notes + resumed + "● Moved. Shall I commit?\n\n✻ Churned for 10s\n\n", status.Waiting},
		{"answer after the limit", limit + notes + resumed + "● Moved.\n\n✻ Churned for 10s\n\n", status.Finished},
		{"question after a recap", limit + recap + "❯ continue\n\n● Moved. Shall I commit?\n\n✻ Churned for 10s\n\n", status.Waiting},
		{"turn running after the limit", limit + notes + resumed + "✳ Drizzling… (6s · thinking)\n\n", status.Working},
		{"turn running with no prompt of its own", limit + notes + "✳ Drizzling… (6s · thinking)\n\n", status.Working},
		{"prompt after an older question", "● Shall I go on?\n\n✻ Baked for 9s\n\n" + recap + "❯ continue\n\n", status.Idle},
	} {
		if got, _ := engine.Match("claude", tc.pane+composer); got != tc.want {
			t.Errorf("%s = %q, want %q", tc.name, got, tc.want)
		}
	}
}
