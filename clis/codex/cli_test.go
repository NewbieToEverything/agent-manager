package codex

import (
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/status"
)

func TestMain(m *testing.M) { clitest.Main(m, fakes) }

func engine(t *testing.T) *status.Engine {
	t.Helper()
	return clitest.Engine(t, "codex", CLI)
}

// Fixtures below mirror real Codex TUI frames, drawn from Codex's own render
// snapshot tests (openai/codex, codex-rs/tui) and a live-captured session
// (2026-07-18). Working/finished frames come from the snapshots; idle, the
// first-run trust dialog, and the usage-limit error were captured live.
func TestCodexRealPanes(t *testing.T) {
	engine := engine(t)
	cases := []struct {
		name string
		pane string
		want string
	}{
		{"codex idle at prompt",
			"› Ask Codex to do anything\n  gpt-5.6-terra medium · /home/dev", status.Idle},
		{"codex active turn",
			"• Working (0s • esc to interrupt)\n\n› Ask Codex to do anything\n  gpt-5.6-terra medium · /home/dev", status.Working},
		{"codex active turn, other status verb",
			"• Analyzing (12s • esc to interrupt)\n\n› Ask Codex to do anything\n  gpt-5.6-terra medium · /home/dev", status.Working},
		{"codex active turn with animations disabled",
			"Working (12s • esc to interrupt)\n\n› Ask Codex to do anything\n  gpt-5.6-terra medium · /home/dev", status.Working},
		{"codex reconnecting turn with details",
			"• Reconnecting... 3/5 (1m 04s • esc to interrupt)\n" +
				"  └ Stream disconnected before completion\n\n" +
				"› Ask Codex to do anything\n  gpt-5.6-terra medium · /home/dev", status.Working},
		{"codex numbered draft is not a dialog",
			"• Working (0s • esc to interrupt)\n\n› 1. keep this as ordinary input\n  gpt-5.6-terra medium · /home/dev", status.Working},
		{"codex option-shaped draft without footer is not a dialog",
			"• Working (0s • esc to interrupt)\n\n› 1. Yes, proceed (y)", status.Working},
		{"codex finished work turn",
			"• Ran echo preparing\n  └ preparing\n\n────────────────────────────────\n\n• Final response.\n\n─ Worked for 2m 05s ─────────────\n\n› Ask Codex to do anything\n  gpt-5.6-terra medium · /home/dev", status.Finished},
		{"codex finished turn ending on a question",
			"• Which file should I edit, A or B?\n\n─ Worked for 3s ─────────────────\n\n› Ask Codex to do anything\n  gpt-5.6-terra medium · /home/dev", status.Waiting},
		{"codex recovered after an earlier error",
			"─ Worked for 1s ─────────────\n\n■ unexpected status 404 Not Found: Unknown error\n\n› fix it?\n\n• Fixed. PR #298792 is ready.\n\n────────────────────────────────\n\n› Ask Codex to do anything\n  gpt-5.6-terra medium · /home/dev", status.Finished},
		{"codex command-approval modal",
			"  $ echo hello world\n\n› 1. Yes, proceed (y)\n  2. Yes, and don't ask again for commands that start with `echo hello world` (p)\n  3. No, and tell Codex what to do differently (esc)\n\n  Press enter to confirm or esc to cancel", status.Waiting},
		{"codex command-approval modal overrides stale working signal",
			"• Working (0s • esc to interrupt)\n\n  $ echo hello world\n\n› 1. Yes, proceed (y)\n  2. No, and tell Codex what to do differently (esc)\n\n  Press enter to confirm or esc to cancel", status.Waiting},
		{"codex command-approval modal after completed turn",
			"• Previous response.\n\n─ Worked for 1s ─────────────\n\n• Working (0s • esc to interrupt)\n\n  $ echo hello world\n\n› 1. Yes, proceed (y)\n  2. No, and tell Codex what to do differently (esc)\n\n  Press enter to confirm or esc to cancel", status.Waiting},
		{"codex first-run trust dialog",
			"Do you trust the contents of this directory? Working with untrusted contents comes with higher risk of prompt injection.\n\n› 1. Yes, continue\n  2. No, quit\n\n  Press enter to continue", status.Waiting},
		{"codex request-user-input selection",
			"  Choose an option.\n\n  › 1. Option 1  First choice.\n    2. Option 2  Second choice.\n\n  tab to add notes | enter to submit answer | esc to interrupt", status.Waiting},
		{"codex usage limit",
			"■ You've hit your usage limit. Upgrade to Plus to continue using Codex, or try again at Jul 22nd, 2026 10:42 AM.\n\n› Ask Codex to do anything", status.Errored},
		// 2026-09-26 real captures, codex 0.155.1 and 0.157.0: a completed
		// turn closes on a dim timestamp label rather than a divider, and
		// 0.157 parks hint rows (usage, tips, scroll) between the transcript
		// and the composer.
		{"codex working with a usage hint above the composer (0.157 real capture)",
			"› WAIT 6 say PONG\n• Working (3s • esc to interrupt)\n\n" +
				"                                                    ⚠ 5h limit: 8% left · resets at 03:42 · /status\n" +
				"› Ask Codex to do anything\n  gpt-5.1-codex default · /private/tmp/am586/work · ⠋", status.Working},
		{"codex working with a tip above the composer",
			"• Working (2s • esc to interrupt)\n\n                     Tip: Run /review to get a code review of your current changes.\n" +
				"› Ask Codex to do anything\n  gpt-5.1-codex default · /private/tmp/am586/work · ⠇", status.Working},
		{"codex working scrolled up in the fullscreen transcript",
			"• Working (0s • esc to interrupt)\n\n                             ↓ Back to bottom · esc\n\n› draft stays here\n\n  GPT-5.6-Sol default · /tmp/project", status.Working},
		{"codex finished on a timestamp label (0.157 real capture)",
			"› WAIT 8 SLOW 12 say PONG\n• PONG\n  02:41\n" +
				"                                     Tip: Run /review to get a code review of your current changes.\n" +
				"› Ask Codex to do anything\n  gpt-5.1-codex default · /private/tmp/am586/work", status.Finished},
		{"codex finished on a done label (0.155 real capture)",
			"› WAIT 8 SLOW 12 say PONG\n• PONG\n  done 2:41 AM\n› Ask Codex to do anything\n  gpt-5.1-codex default · /private/tmp/am586/work", status.Finished},
		{"codex finished on a worked-for label",
			"• Final response.\n  Worked for 1m 5s · 02:41\n\n› Ask Codex to do anything\n  gpt-5.1-codex default · /private/tmp/am586/work", status.Finished},
		{"codex finished on a dated label",
			"• Final response.\n  Sep 3 at 02:41\n\n› Ask Codex to do anything\n  gpt-5.1-codex default · /private/tmp/am586/work", status.Finished},
		{"codex question closed by a timestamp label (0.157 real capture)",
			"› ASK me\n• Which one do you want?\n  02:42\n" +
				"                          Tip: Start a fresh idea with /new; the previous session stays in history.\n" +
				"› Ask Codex to do anything\n  gpt-5.1-codex default · /private/tmp/am586/work", status.Waiting},
		{"codex finished with a usage hint below the label (0.157 real capture)",
			"› WAIT 6 say PONG\n• PONG\n  02:42\n" +
				"                                                    ⚠ 5h limit: 8% left · resets at 03:42 · /status\n" +
				"› Ask Codex to do anything\n  gpt-5.1-codex default · /private/tmp/am586/work", status.Finished},
		{"codex new turn below a timestamp label",
			"• PONG\n  02:41\n› LONG answer\n• Working (3s • esc to interrupt)\n› Ask Codex to do anything\n  gpt-5.1-codex default · /private/tmp/am586/work · ⠇", status.Working},
		{"codex rate-limit model switch dialog (0.157 real capture)",
			"• PONG\n⚠ Heads up, you have less than 10% of your 5h limit left. Run /status for a breakdown.\n  06:43\n" +
				"  Approaching rate limits\n  Switch to gpt-6-luna for lower credit usage?\n" +
				"› 1. Switch to gpt-6-luna                   Fast and affordable model for easier tasks.\n" +
				"  2. Keep current model\n  3. Keep current model (never show again)  Hide future rate limit reminders about switching models\n" +
				"  enter select · esc back", status.Waiting},
		{"codex startup hook review (0.163 real capture)",
			"  >_ OpenAI Codex (v0.163.0)\n     ~/proj\n\n" +
				"  Hooks need review\n  2 hooks are new or changed.\n  Hooks can run outside the sandbox after you trust them.\n\n" +
				"› 1. Review hooks\n  2. Trust all and continue\n  3. Continue without trusting (hooks won't run)\n\n" +
				"  enter confirm · esc skip", status.Waiting},
		{"codex startup update prompt (0.163 source snapshot)",
			"  Update available · 0.0.0 → 9.9.9\n  Release notes: https://github.com/openai/codex/releases/latest\n\n" +
				"› 1. Update now (runs `npm install -g @openai/codex`)                           \n" +
				"  2. Skip\n  3. Skip until next version\n\n  enter continue · esc skip", status.Waiting},
		{"codex resume folder prompt (0.163 real capture)",
			"  Working directory · resume\n  Session = latest cwd recorded in the resumed session\n  Current = your current working directory\n\n" +
				"› 1. Use session directory (/home/dev/other)\n  2. Use current directory (/home/dev/proj)\n" +
				"  3. Always use session directory\n  4. Always use current directory\n\n" +
				"  enter continue · esc use session · ^c quit", status.Waiting},
		{"codex first-run folder trust (0.163 real capture)",
			"  Folder access\n  /home/dev/proj\n\n" +
				"  Trust this folder? Codex can read, edit, and run files here, subject to your permission settings. Folder settings can run code\n" +
				"  automatically, even without a model request. Continue only if you trust these files. Your trust decision will be saved.\n\n" +
				"› 1. Trust and continue\n  2. Quit\n\n  enter continue · esc quit", status.Waiting},
		{"codex first-run folder trust with a multi-word label (0.163 source snapshot)",
			"  Folder access\n  /workspace/project\n\n" +
				"  Trust this folder? Codex can read, edit, and run files here,\n  subject to your permission settings.\n\n" +
				"› 1. Trust and continue\n  2. Quit\n\n  enter continue and create sandbox · esc quit\n\n", status.Waiting},
		{"codex daemon confirmation above the app status row (0.163 source snapshot)",
			"      Restart background server?\n      Active or queued work in other chats may be interrupted.\n\n" +
				"    › 1. Cancel\n      2. Restart\n\n      enter select · esc back\n\n\n\n" +
				"  Service v0.153.0 < Codex CLI v0.154.0 · /daemon", status.Waiting},
		{"codex turn whose output prints a picker footer is still working",
			"› run the installer\n• Ran ./install.sh\n  └ Choose an option.\n    enter continue · esc skip\n\n" +
				"• Working (4s • esc to interrupt)\n\n› Ask Codex to do anything\n  gpt-5.1-codex default · /home/dev", status.Working},
		{"codex finished on a label with runtime metrics",
			"• Final response.\n  02:41 · Local tools: 2 calls (1.2s) • Inference: 1 call (3.4s)\n\n› Ask Codex to do anything\n  gpt-5.1-codex default · /private/tmp/am586/work", status.Finished},
		{"codex question on a worked-for label with runtime metrics",
			"• Which one do you want?\n  Worked for 1m 5s · 02:41 · Responses API overhead: 120ms • TTFT: 0.8s (service)\n\n› Ask Codex to do anything\n  gpt-5.1-codex default · /private/tmp/am586/work", status.Waiting},
		{"codex timestamp-shaped reply row is not a turn end",
			"• Plan:\n  10:30 standup, then review\n› Ask Codex to do anything\n  gpt-5.1-codex default · /private/tmp/am586/work", status.Idle},
		{"codex marker-less turn quoting interrupt hint",
			"  Output:\n\n" +
				"  tool:       mytool\n" +
				"  result:     working\n" +
				"  pattern:    esc to interrupt\n" +
				"  default:    idle\n\n" +
				"› Summarize recent commits\n" +
				"  gpt-5.6-sol medium · /home/dev", status.Idle},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, _ := engine.Match("codex", tc.pane); got != tc.want {
				t.Fatalf("Match(%s) = %q want %q", tc.name, got, tc.want)
			}
		})
	}
}

// 2026-08-23 real capture: codex replays a sent message under the same ›
// marker its composer carries, and indents what wrapped, so a numbered
// message reads as its approval dialog the way claude's does.
func TestCodexSentNumberedMessageDoesNotLookLikeDialog(t *testing.T) {
	engine := engine(t)
	pane := "  This deserves a dedicated CV, not the generic version.\n\n" +
		"─ Worked for 2m 39s ──────────────────────────────────────────\n\n" +
		"› 1. should I use my regular cv or 2. match it to them?\n" +
		"  keep the tone hands-on rather than managerial\n\n" +
		"• Working (12s • esc to interrupt)\n\n" +
		"› Ask Codex to do anything\n"
	if got, matched := engine.Match("codex", pane); got != status.Working || !matched {
		t.Fatalf("Match() = (%q, %t) want (%q, true)", got, matched, status.Working)
	}
}

// Codex 0.163 draws a blocking picker on the composer marker and waits.
// The startup hooks review is the render snapshot rust-v0.163.0 publishes
// (codex-rs/tui/src/snapshots/codex_tui__startup_hooks_review__tests__startup_hooks_review_prompt.snap).
// 0.163.0 is not installed here. The installed 0.164.0 stops at its sign-in
// screen before this dialog; that release's snapshot of the same prompt is
// this text. The footer is "enter confirm · esc skip", not "Press enter to
// confirm", and the selected row is the activity cutoff, so the dialog used
// to read as a finished turn.
func TestCodexBlockingPickersWait(t *testing.T) {
	engine := engine(t)
	hooks := "" +
		"  Hooks need review\n" +
		"  2 hooks are new or changed.\n" +
		"  Hooks can run outside the sandbox\n" +
		"  after you trust them.\n" +
		"\n" +
		"\n" +
		"› 1. Review hooks\n" +
		"  2. Trust all and continue\n" +
		"  3. Continue without trusting (hooks\n" +
		"     won't run)\n" +
		"\n" +
		"  enter confirm · esc skip\n"
	progress := "" +
		"  Hooks need review\n" +
		"  2 hooks are new or changed.\n" +
		"  Hooks can run outside the sandbox\n" +
		"  after you trust them.\n" +
		"  Trusting hooks...\n" +
		"\n" +
		"\n" +
		"›    Review hooks\n" +
		"     Trust all and continue\n" +
		"     Continue without trusting (hooks\n" +
		"     won't run)\n"
	trustError := "" +
		"  Hooks need review\n" +
		"  2 hooks are new or changed.\n" +
		"  Hooks can run outside the sandbox after you trust them.\n" +
		"  Failed to trust hooks: config/batchWrite failed in TUI:\n" +
		"  Invalid configuration: features.fast_mode=true is not\n" +
		"  supported; allowed set [fast_mode=false]\n" +
		"\n" +
		"\n" +
		"› 1. Review hooks\n" +
		"  2. Trust all and continue\n" +
		"  3. Continue without trusting (hooks won't run)\n" +
		"\n" +
		"  enter confirm · esc skip\n"
	// The same picker, drawn under a turn that already closed. The header
	// sits past the turn-end label and the selected row is the cutoff.
	afterTurn := "" +
		"• PONG\n" +
		"  02:41\n" +
		hooks
	// Other 0.163 startup pickers use the same selected-row marker and an
	// "enter confirm" or "enter continue" footer.
	update := "" +
		"  Update available · 0.0.0 → 9.9.9\n" +
		"  Release notes: https://github.com/openai/codex/releases/latest\n" +
		"\n" +
		"› 1. Update now (runs `npm install -g @openai/codex`)                           \n" +
		"  2. Skip\n" +
		"  3. Skip until next version\n" +
		"\n" +
		"  enter continue · esc skip\n"
	migrate := "" +
		"  Codex just got an upgrade. Introducing\n" +
		"  gpt-5.1-codex-max.\n" +
		"\n" +
		"  Upgrade to gpt-5.2-codex for the latest and greatest\n" +
		"  agentic coding model.\n" +
		"\n" +
		"  You can continue using gpt-5.1-codex-mini if you prefer.\n" +
		"\n" +
		"› 1. Try new model                                          \n" +
		"  2. Use existing model\n" +
		"\n" +
		"  enter/esc confirm · ⌃c quit\n"
	cases := []struct {
		name string
		pane string
		want string
	}{
		{"hooks need review", hooks, status.Waiting},
		{"hooks review while trusting", progress, status.Waiting},
		{"hooks review after a trust error", trustError, status.Waiting},
		{"hooks review under a closed turn", afterTurn, status.Waiting},
		{"update picker", update, status.Waiting},
		{"model migration picker", migrate, status.Waiting},
		{"a finished reply that mentions the footer stays finished",
			"• The picker footer reads enter continue once it is up.\n  02:41\n› Ask Codex to do anything\n  gpt-5.1-codex default · /tmp/work", status.Finished},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, _ := engine.Match("codex", tc.pane); got != tc.want {
				t.Fatalf("Match(%s) = %q want %q", tc.name, got, tc.want)
			}
		})
	}
}

const codexComposer = "\n› Ask Codex to do anything\n\n  GPT-5.6-Sol default · ~/src/scheduler"

const codexTurn = "› fix the flaky scheduler test and run the full suite\n\n" +
	"• Running make test-all\n  └ === RUN   TestIntegration\n\n"

func TestCodexCutOffStatusRowIsWorking(t *testing.T) {
	engine := engine(t)
	cases := map[string]string{
		"24 cols, working": "• Working (13m 05s • es…\n" +
			"  └ Tip: For models with\n" +
			"    adjustable\n" +
			"    reasoning, press…\n",
		"24 cols, reasoning header": "• Checking files and pr…\n",
		"24 cols, background wait": "• Waiting for backgroun…\n" +
			"  └ cargo test -p\n" +
			"    codex-core --…\n",
		"40 cols, background wait": "• Waiting for background terminal (13m …\n" +
			"  └ cargo test -p codex-core -- --exact…\n",
		"40 cols, reasoning header": "• Checking files and preparing a respon…\n" +
			"  └ Tip: For models with adjustable\n" +
			"    reasoning, press alt+. to increase\n" +
			"    reasoning effort or alt+, to…\n",
		"40 cols, inline background terminal": "• Working (13m 05s • esc to interrupt) …\n",
		"60 cols, background wait":            "• Waiting for background terminal (13m 05s • esc to interru…\n",
		"60 cols, reasoning header": "• Checking files and preparing a response (13m 05s • esc to…\n" +
			"  └ Tip: For models with adjustable reasoning, press alt+.\n" +
			"    to increase reasoning effort or alt+, to decrease it.\n",
		"80 cols, inline background terminal": "• Working (13m 05s • esc to interrupt) · 1 background terminal running · /ps to…\n" +
			"  └ checking command policy for deployment commands, production credentials, an…\n",
		"80 cols, long reasoning header": "• Investigating intermittent scheduler deadlock under heavy parallel load (13m …\n" +
			"  └ Tip: For models with adjustable reasoning, press alt+. to increase reasoning\n" +
			"    effort or alt+, to decrease it.\n",
		"animations off, timer kept": "Waiting for background terminal (13m 05s • esc to…\n",
		"blinking bullet off frame":  "◦ Checking files and preparing a respon…\n",
	}
	for name, row := range cases {
		pane := codexTurn + row + "\n" + codexComposer
		if got, ok := engine.Match("codex", pane); !ok || got != status.Working {
			t.Errorf("%s: Match = %q, %v; want working", name, got, ok)
		}
		if hold := engine.TypingHold("codex", pane); hold != status.Working {
			t.Errorf("%s: TypingHold = %q; want working", name, hold)
		}
	}
}

func TestCodexStatusRowWithBlocksBelowIsWorking(t *testing.T) {
	engine := engine(t)
	row := "• Working (13m 05s • esc to interrupt)\n"
	cases := map[string]string{
		"two detail rows": row +
			"  └ checking 日本語 ｶﾞﾊﾟ policy\n" +
			"  └ existing details\n",
		"hook row over a wrapped tip": row +
			"  └ Running PreToolUse hook: checking command policy\n" +
			"  └ Tip: For models with adjustable reasoning, press alt+. to\n" +
			"    increase reasoning effort or alt+, to decrease it.\n",
		"background terminals row": row +
			"  └ Tip: For models with adjustable reasoning, press alt+. to increase reasoning effort or alt+, to decrease it.\n" +
			"\n" +
			"  2 background terminals running · /ps to view · /stop to close\n",
		"queued follow-up": row +
			"\n" +
			"• Queued follow-up inputs\n" +
			"  ↳ Queued follow-up question\n" +
			"    ⇧← edit last queued message\n",
		"details and queued follow-up": row +
			"  └ First detail line\n" +
			"    Second detail line\n" +
			"\n" +
			"• Queued follow-up inputs\n" +
			"  ↳ Queued follow-up question\n" +
			"    ⇧← edit last queued message\n",
		"pending steer": row +
			"\n" +
			"• Messages to be submitted after next tool call\n" +
			"  (press esc to interrupt and send immediately)\n" +
			"  ↳ Please continue.\n",
		"pending steer wrapped on a narrow pane": row +
			"\n" +
			"• Messages to\n" +
			"  be submitted\n" +
			"  after next\n" +
			"  tool call\n" +
			"  ↳ Please\n" +
			"    continue.\n",
		"pending steer above queued follow-up": row +
			"\n" +
			"• Messages to be submitted after next tool call\n" +
			"  (press esc to interrupt and send immediately)\n" +
			"  ↳ Please continue.\n" +
			"\n" +
			"• Queued follow-up inputs\n" +
			"  ↳ Queued follow-up question\n" +
			"    ⇧← edit last queued message\n",
	}
	for name, below := range cases {
		pane := codexTurn + below + "\n" + codexComposer
		if got, ok := engine.Match("codex", pane); !ok || got != status.Working {
			t.Errorf("%s: Match = %q, %v; want working", name, got, ok)
		}
		if hold := engine.TypingHold("codex", pane); hold != status.Working {
			t.Errorf("%s: TypingHold = %q; want working", name, hold)
		}
	}
}

func TestCodexRestingTurnWithCutTextIsNotWorking(t *testing.T) {
	engine := engine(t)
	cases := []struct {
		name string
		pane string
		want string
	}{
		{"finished on a cut command",
			"• Ran cargo test -p codex-core -- --exact scheduler::tests::flaky_deadl…\n" +
				"  └ ok\n" +
				"\n" +
				"  Worked for 2m 05s • 02:41\n" + codexComposer, status.Finished},
		{"finished on text ending in an ellipsis",
			"• Done, the suite passes now. Next I would look at the retry loop…\n" +
				"  Worked for 2m 05s • 02:41\n" + codexComposer, status.Finished},
		{"finished on a quoted cut status row",
			"• The status row read (13m 05s • esc to …\n" +
				"  Worked for 3s • 02:41\n" + codexComposer, status.Finished},
		{"finished on a quoted status row",
			"• While it runs the row reads • Working (12s • esc to interrupt)\n" +
				"  and then clears.\n" +
				"  Worked for 3s • 02:41\n" + codexComposer, status.Finished},
		{"quoted status row above the newest output",
			"• Working (12s • esc to interrupt)\n" +
				"• That row is what a running turn shows.\n" +
				"  Worked for 3s • 02:41\n" + codexComposer, status.Finished},
		{"finished with a background terminals row",
			"• Started the dev server.\n" +
				"  Worked for 3s • 02:41\n" +
				"\n" +
				"  1 background terminal running · /ps to view · /stop to close\n" + codexComposer, status.Finished},
		{"resting at the composer", "› Ask Codex to do anything\n\n  GPT-5.6-Sol default · ~/src/scheduler", status.Idle},
	}
	for _, tc := range cases {
		if got, _ := engine.Match("codex", tc.pane); got != tc.want {
			t.Errorf("%s: Match = %q; want %q", tc.name, got, tc.want)
		}
		if hold := engine.TypingHold("codex", tc.pane); hold != "" {
			t.Errorf("%s: TypingHold = %q; want none", tc.name, hold)
		}
	}
}

// A short reply that ends on an ellipsis right above the composer reads the
// same as a reasoning header cut by a narrow pane, since the header's bold
// styling is gone once the pane is stripped. The rule keeps reading it as
// working; the poller's stuck grace settles a static pane within 15s. Codex
// prints a "Worked for" row when a turn ends, so a finished turn normally
// matches turn_end instead.
func TestCodexShortReplyEndingInEllipsisReadsAsWorking(t *testing.T) {
	engine := engine(t)
	reply := "• Sure, starting with the retry loop…\n"
	cases := map[string]string{
		"bare reply":       reply + codexComposer,
		"reply after turn": codexTurn + reply + codexComposer,
	}
	for name, pane := range cases {
		if got, ok := engine.Match("codex", pane); !ok || got != status.Working {
			t.Errorf("%s: Match = %q, %v; want working", name, got, ok)
		}
	}
}

// Codex 0.179.0 frames its composer between two horizontal rules above the
// status footer. The upper rule sits in the activity region and must not be
// mistaken for a turn-end marker while the turn is still running.
func codex0179Pane(body string) string {
	rule := strings.Repeat("─", 80)
	return body + "\n" +
		rule + "\n" +
		"› Ask Codex to do anything\n" +
		rule + "\n" +
		"  GPT-6-Luna low · /workspace/demo\n" +
		"  codex-demo-4f2a9c · ready\n" +
		"  ← for agents · ? for shortcuts                      ⚠ 2 warnings · f2 to view"
}

func TestCodex0179ActiveTurnAboveComposerRuleIsWorking(t *testing.T) {
	engine := engine(t)
	cases := map[string]string{
		"working row": "› run the checks and report\n\n" +
			"• Running the full suite\n" +
			"  └ ok\n\n" +
			"◦ Working (12s • esc to interrupt)",
		"working row with background terminal": "› run the dev server\n\n" +
			"• Checking the page\n\n" +
			"◦ Working (17s • esc to interrupt) · 1 background terminal running · /ps to view",
		"filled bullet": "› run the checks and report\n\n" +
			"• Working (16s • esc to interrupt) · 1 background terminal running · /ps to view",
		"blank row above composer rule": "› run the checks and report\n\n" +
			"• Running the full suite\n\n" +
			"◦ Working (12s • esc to interrupt)\n",
		"after completed turn": "› first question\n\n" +
			"▸ Worked for 12s • 13:55\n\n" +
			"• First answer.\n\n" +
			"› second question\n\n" +
			"• Running the next checks\n\n" +
			"◦ Working (3s • esc to interrupt)",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			pane := codex0179Pane(body)
			if got, ok := engine.Match("codex", pane); !ok || got != status.Working {
				t.Fatalf("Match = %q, %v; want %q, true", got, ok, status.Working)
			}
			if hold := engine.TypingHold("codex", pane); hold != status.Working {
				t.Fatalf("TypingHold = %q; want %q", hold, status.Working)
			}
		})
	}
	t.Run("blank row between top rule and composer", func(t *testing.T) {
		rule := strings.Repeat("─", 80)
		pane := "› run the checks and report\n\n" +
			"◦ Working (12s • esc to interrupt)\n\n" +
			rule + "\n\n" +
			"› Ask Codex to do anything\n" +
			rule + "\n" +
			"  GPT-6-Luna low · /workspace/demo\n" +
			"  codex-demo-4f2a9c · ready"
		if got, ok := engine.Match("codex", pane); !ok || got != status.Working {
			t.Fatalf("Match = %q, %v; want %q, true", got, ok, status.Working)
		}
		if hold := engine.TypingHold("codex", pane); hold != status.Working {
			t.Fatalf("TypingHold = %q; want %q", hold, status.Working)
		}
	})
}

func TestCodex0179ActiveTurnWithMultiLineDraftIsWorking(t *testing.T) {
	engine := engine(t)
	rule := strings.Repeat("─", 80)
	body := "› run the checks and report\n\n" +
		"• Running make test\n" +
		"  └ ok\n\n" +
		"◦ Working (12s • esc to interrupt)"
	cases := map[string]string{
		"continuation directly above bottom rule": "› rename the flag and update the docs\n" +
			"  then fix the example in the README\n",
		"blank row above bottom rule": "› rename the flag and update the docs\n" +
			"  then fix the example in the README\n\n",
	}
	for name, draft := range cases {
		t.Run(name, func(t *testing.T) {
			pane := body + "\n" +
				rule + "\n" +
				draft +
				rule + "\n" +
				"  GPT-6-Luna low · /workspace/demo"
			if got, matched := engine.Match("codex", pane); got != status.Working || !matched {
				t.Fatalf("Match = %q, %v; want %q, true", got, matched, status.Working)
			}
			if hold := engine.TypingHold("codex", pane); hold != status.Working {
				t.Fatalf("TypingHold = %q; want %q", hold, status.Working)
			}
		})
	}
}

func TestCodex0179FinishedTurnWithSummaryAndComposerRule(t *testing.T) {
	engine := engine(t)
	cases := map[string]struct {
		body string
		want string
	}{
		"summary above final reply": {
			body: "› run the checks\n\n" +
				"▸ Worked for 39s • 13:55\n\n" +
				"• All checks passed. E2E-DONE",
			want: status.Finished,
		},
		"summary closes the reply": {
			body: "› run the checks\n\n" +
				"• All checks passed.\n\n" +
				"▸ Worked for 39s • 13:55",
			want: status.Finished,
		},
		"summary above a question": {
			body: "› tell me what to edit\n\n" +
				"▸ Worked for 3s • 13:55\n\n" +
				"• Which file should I edit, A or B?",
			want: status.Waiting,
		},
		"question above closing summary": {
			body: "› tell me what to edit\n\n" +
				"• Which file should I edit, A or B?\n\n" +
				"▸ Worked for 3s • 13:55",
			want: status.Waiting,
		},
		"quoted signals in final reply": {
			body: "› explain the status rows\n\n" +
				"▸ Worked for 5s • 13:55\n\n" +
				"• The picker footer says Press enter to confirm or esc to cancel.\n" +
				"  ■ unexpected error example\n" +
				"  ◦ Working (12s • esc to interrupt)",
			want: status.Finished,
		},
		"quoted working row at end of final reply": {
			body: "▸ Worked for 5s • 13:55\n\n" +
				"• Here is the captured output:\n" +
				"  • Working (12s • esc to interrupt)",
			want: status.Finished,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, matched := engine.Match("codex", codex0179Pane(tc.body))
			if got != tc.want {
				t.Fatalf("Match = %q, %v; want %q", got, matched, tc.want)
			}
			if hold := engine.TypingHold("codex", codex0179Pane(tc.body)); hold != "" {
				t.Fatalf("TypingHold = %q; want none", hold)
			}
			if name == "quoted working row at end of final reply" {
				if hold := engine.TypingHold("codex", codex0179Pane(tc.body)); hold == status.Working {
					t.Fatalf("TypingHold = %q; quoted working row must not block", hold)
				}
			}
		})
	}
}

func TestCodex0179SummaryOnlyTurnIsFinished(t *testing.T) {
	engine := engine(t)
	pane := codex0179Pane("▸ Worked for 39s • 13:55")
	if got, matched := engine.Match("codex", pane); got != status.Finished || !matched {
		t.Fatalf("Match = %q, %v; want %q, true", got, matched, status.Finished)
	}
	if hold := engine.TypingHold("codex", pane); hold != "" {
		t.Fatalf("TypingHold = %q; want none", hold)
	}
}

func TestCodex0179SummaryHeadDoesNotHideActiveWorkingRow(t *testing.T) {
	engine := engine(t)
	cases := map[string]string{
		"async question": "▸ Worked for 3s • 13:55\n\n" +
			"? Which color do you prefer?\n\n  • Blue\n  • Green\n\n" +
			"• Async question started\n\n• Working (3s • esc to interrupt)",
		"ordinary message": "▸ Worked for 3s • 13:55\n\n" +
			"• A normal assistant update.\n\n• Working (3s • esc to interrupt)",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			pane := codex0179Pane(body)
			if got, ok := engine.Match("codex", pane); !ok || got != status.Working {
				t.Fatalf("Match = %q, %v; want %q, true", got, ok, status.Working)
			}
			if hold := engine.TypingHold("codex", pane); hold != status.Working {
				t.Fatalf("TypingHold = %q; want %q", hold, status.Working)
			}
		})
	}
	finished := codex0179Pane("▸ Worked for 3s • 13:55\n\n" +
		"? Which color do you prefer?\n\n  • Blue\n  • Green\n\n• Async question started")
	if got, ok := engine.Match("codex", finished); !ok || got != status.Waiting {
		t.Fatalf("completed async question Match = %q, %v; want %q, true", got, ok, status.Waiting)
	}
}

func TestCodex0179LegacyAdjacentRuleStillEndsTurn(t *testing.T) {
	engine := engine(t)
	pane := "• Fixed.\n────────\n› Ask Codex to do anything\n  GPT-6-Luna low · /workspace/demo"
	if got, matched := engine.Match("codex", pane); got != status.Finished || !matched {
		t.Fatalf("Match = %q, %v; want %q, true", got, matched, status.Finished)
	}
}

func TestCodex0179FullTurnTextKeepsFinalReplyAfterSummary(t *testing.T) {
	engine := engine(t)
	pane := codex0179Pane("› run the checks\n\n" +
		"• Ran make test\n\n" +
		"▸ Worked for 39s • 13:55\n\n" +
		"• All checks passed.")
	got, _, ok := engine.FullTurnText("codex", pane)
	if !ok || got != "• Ran make test\n\n• All checks passed." {
		t.Fatalf("FullTurnText = %q, %v; want final reply without summary chrome", got, ok)
	}
}

func TestCodex0179FullTurnTextPromptAbsentKeepsPreSummaryProse(t *testing.T) {
	engine := engine(t)
	pane := codex0179Pane("• Ran make test\n\n" +
		"▸ Worked for 5s • 13:55\n\n" +
		"• All checks passed.")
	got, bounded, ok := engine.FullTurnText("codex", pane)
	if !ok || bounded || got != "• Ran make test\n\n• All checks passed." {
		t.Fatalf("FullTurnText = %q bounded=%v ok=%v; want full turn prose without summary chrome", got, bounded, ok)
	}
}

func TestCodex0179FullTurnTextPromptAbsentLegacySummaryStillBoundsTurn(t *testing.T) {
	engine := engine(t)
	cases := map[string]string{
		"bare rule":               "────────",
		"worked-for closing line": "─── Worked for 2s ───",
	}
	for name, boundary := range cases {
		t.Run(name, func(t *testing.T) {
			pane := codex0179Pane("• First answer.\n\n" +
				boundary + "\n\n" +
				"• Second answer.")
			got, bounded, ok := engine.FullTurnText("codex", pane)
			if !ok || !bounded || got != "• Second answer." {
				t.Fatalf("FullTurnText = %q bounded=%v ok=%v; want newest turn after legacy summary", got, bounded, ok)
			}
		})
	}
}

func TestCodex0179IdlePaneWithComposerRule(t *testing.T) {
	engine := engine(t)
	pane := codex0179Pane("" +
		"  >_ OpenAI Codex (v0.179.0)\n" +
		"     /workspace/demo\n\n" +
		"  To get started, describe a task or try one of these commands:\n\n" +
		"  /init - create an AGENTS.md file with instructions for Codex\n" +
		"  /status - show current session configuration\n" +
		"  /permissions - choose what Codex is allowed to do\n" +
		"  /model - choose what model and reasoning effort to use\n" +
		"  /review - review any changes and find issues\n\n" +
		"  Local  ^x b cycle")
	if got, matched := engine.Match("codex", pane); got != status.Idle || matched {
		t.Fatalf("Match = %q, %v; want %q, false", got, matched, status.Idle)
	}
	if hold := engine.TypingHold("codex", pane); hold != "" {
		t.Fatalf("TypingHold = %q; want none", hold)
	}
}

func TestCodex0179DialogsWait(t *testing.T) {
	engine := engine(t)
	rule := strings.Repeat("─", 80)
	cases := map[string]string{
		"approval": "  $ echo hello world\n\n" +
			"  ── approval ──\n" +
			"  › 1. Yes, proceed (y)\n" +
			"    2. No, and tell Codex what to do differently (esc)\n" +
			"  ──────────────\n" +
			"  Press enter to confirm or esc to cancel",
		"confirmation": "  Trust this folder? Codex can read, edit, and run files here.\n\n" +
			rule + "\n" +
			"› 1. Trust and continue\n" +
			"  2. Quit\n" +
			rule + "\n" +
			"  enter continue · esc quit",
		"picker": "  Hooks need review\n" +
			"  2 hooks are new or changed.\n\n" +
			rule + "\n" +
			"› 1. Review hooks\n" +
			"  2. Trust all and continue\n" +
			rule + "\n" +
			"  enter confirm · esc skip",
	}
	for name, pane := range cases {
		t.Run(name, func(t *testing.T) {
			if got, ok := engine.Match("codex", pane); !ok || got != status.Waiting {
				t.Fatalf("Match = %q, %v; want %q, true", got, ok, status.Waiting)
			}
			if hold := engine.TypingHold("codex", pane); hold != status.Waiting {
				t.Fatalf("TypingHold = %q; want %q", hold, status.Waiting)
			}
		})
	}
}

// The older bare divider turn-end label stays recognised when it closes a
// turn above the composer, separated from the prompt by a blank row.
func TestCodexLegacyBareRuleTurnEndStillFinished(t *testing.T) {
	engine := engine(t)
	pane := "• Fixed the failing test.\n\n" +
		"────────────────────────────────\n\n" +
		"› Ask Codex to do anything\n" +
		"  GPT-5.6-Sol default · /workspace/demo"
	if got, ok := engine.Match("codex", pane); !ok || got != status.Finished {
		t.Fatalf("Match = %q, %v; want %q, true", got, ok, status.Finished)
	}
	if hold := engine.TypingHold("codex", pane); hold != "" {
		t.Fatalf("TypingHold = %q; want none", hold)
	}
}

func TestTurnEndedState(t *testing.T) {
	engine := engine(t)
	cases := []struct {
		name   string
		region string
		want   string
	}{
		{"plain response", "• Final response.\n\n", status.Finished},
		{"question response", "• Which file should I edit, A or B?\n\n", status.Waiting},
		{"question above trailing separator", "• Which file?\n\n────────────\n", status.Waiting},
		{"async question block", "› request_user_input_async\n\n? Choose a color?\n\n  • Blue\n  • Green\n\n• Async question started\n", status.Waiting},
		{"async question block with trailing separator", "› request_user_input_async\n▸ Worked for 4s • 8:31 PM\n\n? Choose a color?\n\n  • Blue\n  • Green\n\n• Async question started\n\n────────────\n", status.Waiting},
		{"answered async question", "› request_user_input_async\n? Choose a color?\n\n  • Blue\n  • Green\n• Asked\n› Blue\n▸ Worked for 1s • 1:00 PM\n• Thanks, you prefer blue.\n", status.Finished},
		{"skipped async question", "› request_user_input_async\n? Choose a color?\n\n  • Blue\n  • Green\n• Asked\n› Skip this question and reply done.\n▸ Worked for 1s • 1:00 PM\n• Skipped\n", status.Finished},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := engine.TurnEndedState("codex", tc.region); got != tc.want {
				t.Fatalf("TurnEndedState = %q want %q", got, tc.want)
			}
		})
	}
}

func TestCodexAsyncQuestionTurnState(t *testing.T) {
	engine := engine(t)
	cases := []struct {
		name string
		pane string
		want string
	}{
		{"async question followed by non-question completion", "› request_user_input_async\n\n▸ Worked for 4s • 8:31 PM\n\n? Which color do you prefer?\n\n  • Blue\n  • Green\n\n• Async question started\n\n────────────────────────────────\n› Ask Codex to do anything\n────────────────────────────────\n  GPT-6.2 Sol low", status.Waiting},
		{"answered question with retained options", "› request_user_input_async\n\n? Which color do you prefer?\n\n  • Blue\n  • Green\n\n• Async question started\n\n› Blue\n\n▸ Worked for 1s • 8:32 PM\n\n• Thanks, you prefer blue.\n\n────────────────────────────────\n› Ask Codex to do anything\n────────────────────────────────\n  GPT-6.2 Sol low", status.Finished},
		{"skipped question with retained options", "› request_user_input_async\n\n? Which weather do you prefer?\n\n  • Sunny\n  • Rainy\n\n• Second async question started\n\n› Skip this question and reply done.\n\n▸ Worked for 1s • 8:34 PM\n\n• Skipped\n\n────────────────────────────────\n› Ask Codex to do anything\n────────────────────────────────\n  GPT-6.2 Sol low", status.Finished},
		{"ordinary question and bullets are not a block", "› Explain this\n\n▸ Worked for 1s • 8:35 PM\n\n• Is `?` punctuation useful?\n\n  • This is ordinary prose.\n  • It is not a question block.\n\n• Done.\n\n────────────────────────────────\n› Ask Codex to do anything\n────────────────────────────────\n  GPT-6.2 Sol low", status.Finished},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, ok := engine.Match("codex", tc.pane); !ok || got != tc.want {
				t.Fatalf("Match = %q, %v; want %q, true", got, ok, tc.want)
			}
		})
	}
}

func TestInputDraft(t *testing.T) {
	engine := engine(t)
	if _, ok := engine.InputDraft("codex", "› Ask Codex to do anything\n  gpt-5.6-terra medium · /home/dev"); ok {
		t.Fatal("codex placeholder should not read as a draft")
	}
	if draft, ok := engine.InputDraft("codex", "› rename the flag\n  gpt-5.6-terra medium · /home/dev"); !ok || draft != "rename the flag" {
		t.Fatalf("codex draft = %q ok=%v", draft, ok)
	}
}

// codex draws a queued follow-up under the running step and a done time under
// a finished reply; neither is part of the reply the row quotes.
func TestLastMessageSkipsCodexQueuedFollowUpAndDoneTime(t *testing.T) {
	engine := engine(t)
	transcript := "› Run the shell command `sleep 25; echo first-done` and reply with one short sentence.\n" +
		"\n" +
		"• Running sleep 25; echo first-done\n" +
		"\n" +
		"• Working (12s • esc to interrupt)\n" +
		"\n"
	composer := "› Ask Codex to do anything\n" +
		"  gpt-5.1-codex default · /home/dev"
	queued := transcript +
		"• Queued follow-up inputs\n" +
		"  ↳ Also, after that finishes, tell me in one plain sentence what a terminal multiplexer is.\n" +
		"    shift + ← edit last queued message\n" +
		"\n" +
		composer
	want, _, _ := engine.LastMessage("codex", transcript+composer)
	if line, _, ok := engine.LastMessage("codex", queued); !ok || line != want {
		t.Fatalf("queued pane quote = %q ok=%v, want %q as without the queued block", line, ok, want)
	}

	narrow := transcript +
		"• Queued follow-up\n" +
		"  inputs\n" +
		"  ↳ Also, after that\n" +
		"    finishes, tell me\n" +
		"    what tmux is.\n" +
		"    shift + ← edit\n" +
		"    last queued\n" +
		"    message\n" +
		"\n" +
		composer
	if line, _, ok := engine.LastMessage("codex", narrow); !ok || line != want {
		t.Fatalf("narrow queued pane quote = %q ok=%v, want %q as without the queued block", line, ok, want)
	}

	wrapped := transcript +
		"• Queued\n" +
		"  follow-up\n" +
		"  inputs\n" +
		"  ↳ Also, after that\n" +
		"    finishes, tell me\n" +
		"    what tmux is.\n" +
		"    shift + ← edit\n" +
		"    last queued\n" +
		"    message\n" +
		"\n" +
		composer
	if line, _, ok := engine.LastMessage("codex", wrapped); !ok || line != want {
		t.Fatalf("wrapped 22-col queued pane quote = %q ok=%v, want %q as without the queued block", line, ok, want)
	}

	done := "› Tea or coffee?\n" +
		"\n" +
		"• Tea, good choice.\n" +
		"  done 12:59 AM\n" +
		"\n" +
		"› Ask Codex to do anything\n" +
		"  gpt-5.1-codex default · /home/dev"
	if line, _, ok := engine.LastMessage("codex", done); !ok || line != "Tea, good choice." {
		t.Fatalf("done pane quote = %q ok=%v, want the reply alone", line, ok)
	}

	reply := "› Status?\n" +
		"\n" +
		"• Queued\n" +
		"  done 12:59 AM\n" +
		"\n" +
		"› Ask Codex to do anything\n" +
		"  gpt-5.1-codex default · /home/dev"
	if line, _, ok := engine.LastMessage("codex", reply); !ok || line != "Queued" {
		t.Fatalf("genuine reply 'Queued' quote = %q ok=%v, want 'Queued'", line, ok)
	}
}

// codex 0.159 joins the turn label's parts with "•" and reads a sub-second
// turn as "<1s" (real 0.159.2 and 0.163.0 captures); a background terminal's
// row below the label belongs to no reply.
func TestLastMessageSkipsCodexBulletedTurnLabel(t *testing.T) {
	engine := engine(t)
	composer := "› Ask Codex to do anything\n  mock-model default · ~/proj\n  ? for shortcuts"
	for _, label := range []string{
		"  Worked for <1s • 19:23",
		"  Worked for 3s • 19:24",
		"  Worked for 1m 5s • 02:41 • Local tools: 2 calls (1.2s) • Inference: 1 call (3.4s)",
		"  Worked for 10s • 20:58\n  1 background terminal running · /ps to view · /stop to close",
	} {
		pane := "› say hello\n• finished, and hello.\n" + label + "\n" + composer
		if line, _, ok := engine.LastMessage("codex", pane); !ok || line != "finished, and hello." {
			t.Errorf("label %q: quote = %q ok=%v, want the reply alone", label, line, ok)
		}
		if got, _ := engine.Match("codex", pane); got != status.Finished {
			t.Errorf("label %q: Match = %q want %q", label, got, status.Finished)
		}
	}
}

// a message sent with Enter during a turn is drawn under the running step as
// "Messages to be submitted ..." until the tool call ends, and a rejected
// steer re-appears under an end-of-turn heading; the heading wraps on a
// narrow pane, and none of it is the reply the row quotes.
func TestLastMessageSkipsCodexPendingMessages(t *testing.T) {
	engine := engine(t)
	transcript := "› Run the shell command `sleep 60` in the foreground and wait for it to finish.\n" +
		"\n" +
		"• Running sleep 60\n" +
		"\n" +
		"• Working (12s • esc to interrupt)\n" +
		"\n"
	composer := "› Ask Codex to do anything\n" +
		"  gpt-5.1-codex default · /home/dev"
	want, _, _ := engine.LastMessage("codex", transcript+composer)
	blocks := map[string]string{
		"120 cols": "• Messages to be submitted after next tool call (press esc to interrupt and send immediately)\n" +
			"  ↳ Please also say hello when done.\n",
		"22 cols": "• Messages to be\n" +
			"  submitted after\n" +
			"  next tool call\n" +
			"  (press esc to\n" +
			"  interrupt and send\n" +
			"  immediately)\n" +
			"  ↳ Please also say\n" +
			"    hello when done.\n",
		"15 cols": "• Messages to\n" +
			"  be submitted\n" +
			"  after next\n" +
			"  tool call\n" +
			"  (press esc to\n" +
			"  interrupt and\n" +
			"  send\n" +
			"  immediately)\n" +
			"  ↳ Please also\n" +
			"    say hello\n" +
			"    when done.\n",
		"end of turn, 120 cols": "• Messages to be submitted at end of turn\n" +
			"  ↳ Rejected steer that will be retried.\n",
		"end of turn, 15 cols": "• Messages to\n" +
			"  be submitted at\n" +
			"  end of turn\n" +
			"  ↳ Rejected\n" +
			"    steer.\n",
	}
	for name, block := range blocks {
		pane := transcript + block + "\n" + composer
		if line, _, ok := engine.LastMessage("codex", pane); !ok || line != want {
			t.Errorf("%s pending block quote = %q ok=%v, want %q as without the block", name, line, ok, want)
		}
	}

	reply := "› Status?\n" +
		"\n" +
		"• Messages arrive in order.\n" +
		"  done 12:59 AM\n" +
		"\n" +
		composer
	if line, _, ok := engine.LastMessage("codex", reply); !ok || line != "Messages arrive in order." {
		t.Fatalf("genuine reply starting 'Messages' quote = %q ok=%v", line, ok)
	}

	for name, text := range map[string]struct{ body, want string }{
		"one line":  {"• Messages to be retried go to the dead-letter queue.\n", "Messages to be retried go to the dead-letter queue."},
		"wrapped":   {"• Messages to\n  be retried go to the DLQ.\n", "Messages to be retried go to the DLQ."},
		"submitted": {"• Messages to be submitted soon are batched.\n", "Messages to be submitted soon are batched."},
	} {
		pane := "› Status?\n\n" + text.body + "  done 12:59 AM\n\n" + composer
		if line, _, ok := engine.LastMessage("codex", pane); !ok || line != text.want {
			t.Errorf("%s genuine reply quote = %q ok=%v, want %q", name, line, ok, text.want)
		}
	}
}

// Echo shapes verified live on 2026-08-23 on codex v0.56: the trust dialog and
// the composer share the › marker.
func TestLastUserEcho(t *testing.T) {
	engine := engine(t)
	pane := "> You are in /private/tmp/work\n" +
		"  Do you trust the contents of this directory?\n" +
		"› 1. Yes, continue\n" +
		"  2. No, quit\n" +
		"  Press enter to continue\n" +
		"› Reply with exactly: CODEX ECHO TEST DONE.\n" +
		"• CODEX ECHO TEST DONE.\n" +
		"› Ask Codex to do anything\n" +
		"  gpt-5.6-luna medium · /private/tmp/work"
	if echoed, ok := engine.LastUserEcho("codex", pane); !ok || echoed != "Reply with exactly: CODEX ECHO TEST DONE." {
		t.Fatalf("codex echo = %q ok=%v", echoed, ok)
	}
	if line, anchored, ok := engine.LastMessage("codex", pane); !ok || !anchored || line != "CODEX ECHO TEST DONE." {
		t.Fatalf("codex reply = %q anchored=%v ok=%v", line, anchored, ok)
	}

	// 2026-09-26 real capture, codex 0.157.0: the timestamp label and the
	// tip row above the composer are the tool's frame, not the reply.
	hintPane := "› ASK me\n" +
		"• Which one do you want?\n" +
		"  02:42\n" +
		"                          Tip: Start a fresh idea with /new; the previous session stays in history.\n" +
		"› Ask Codex to do anything\n" +
		"  gpt-5.1-codex default · /private/tmp/am586/work"
	if line, anchored, ok := engine.LastMessage("codex", hintPane); !ok || !anchored || line != "Which one do you want?" {
		t.Fatalf("codex reply under hint rows = %q anchored=%v ok=%v", line, anchored, ok)
	}
}

// The turn bound reads a prompt the way LastUserEcho does, so an open dialog's
// options, drawn behind the composer's own › marker, cannot pass for one. Row
// shapes as verified live in TestLastUserEcho.
func TestFullTurnTextBounds(t *testing.T) {
	engine := engine(t)
	cases := []struct {
		name, pane, want string
	}{
		{
			name: "codex keeps the reply while a permission dialog is open",
			pane: "› Reply with exactly: CODEX ECHO TEST DONE.\n" +
				"• CODEX ECHO TEST DONE.\n" +
				"─── Worked for 2s ───\n" +
				"  Allow codex to run this command?\n" +
				"› 1. Yes, allow\n" +
				"  2. No\n" +
				"› Ask Codex to do anything",
			want: "• CODEX ECHO TEST DONE.",
		},
		{
			name: "codex drops a command's output under its own glyph",
			pane: "› a prompt\n" +
				"• Ran command\n" +
				"  └ ok\n" +
				"    more output\n" +
				"• The answer.\n" +
				"─── Worked for 2s ───\n" +
				"› ",
			want: "• Ran command\n• The answer.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text, _, ok := engine.FullTurnText("codex", tc.pane)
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
	pending := "› new question that wraps\n  continuation of the new question\n› "
	for _, answered := range []bool{false, true} {
		pane, want := pending, ""
		if answered {
			pane = "› original question\n• Previous answer.\n─── Worked for 2s ───\n" + pending
			want = "• Previous answer."
		}
		if got, _, ok := engine.FullTurnText("codex", pane); !ok || got != want {
			t.Fatalf("answered=%v: copied %q, ok=%v; want %q", answered, got, ok, want)
		}
	}
}

func TestFullTurnTextResultWithBlankLine(t *testing.T) {
	pane := "› question\n" +
		"• Ran command\n" +
		"  └ first output line\n" +
		"\n" +
		"    second output line\n" +
		"• Answer.\n" +
		"  reply continuation\n" +
		"› "
	want := "• Ran command\n\n• Answer.\n  reply continuation"
	if got, _, ok := engine(t).FullTurnText("codex", pane); !ok || got != want {
		t.Fatalf("copied %q, ok=%v; want %q", got, ok, want)
	}
}

func TestPlainPaneLeavesOutTheComposerHint(t *testing.T) {
	engine := engine(t)
	rule := strings.Repeat("─", 40)
	clitest.WantPlainPane(t, engine, "codex", "codex draft opening on the hint's words", []string{rule, "› Ask Codex to do anything about the login bug", rule}, 1, []string{rule, "› Ask Codex to do anything about the login bug", rule})
}
