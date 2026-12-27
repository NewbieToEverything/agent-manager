package execution

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/hooks"
	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/store"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

// A hooks review dialog blocks on the user. The selected row is the
// activity cutoff and no waiting rule used to match, so a session that
// was working settled to finished once the pane stopped changing.
func TestQuietCodexHooksReviewStaysWaiting(t *testing.T) {
	disableQuietEndGrace(t)
	m := buildModel(t)
	defaultEngine(t, m)
	sess := store.Session{ID: "hooks-review", Tool: "codex", Status: status.Working}
	pane := "" +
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
	seedRegionHash(t, m, sess, pane)
	if got := deriveStatus(t, m, sess, pane, true); got != status.Waiting {
		t.Fatalf("quiet hooks review = %q, want waiting", got)
	}
}

// A failed turn fires StopFailure instead of Stop and still draws its
// turn summary under the error, so the pane reads finished. The hook's
// errored stands until the next prompt or Stop replaces it.
func TestHookErroredHoldsOverTheFailedTurnSummary(t *testing.T) {
	m := buildModel(t)
	defaultEngine(t, m)
	reportThroughHooks(t, m, "claude")
	sess := store.Session{ID: "hooked-failed", Tool: "claude", Status: status.Working}
	writeHookStatus(t, m, sess.ID, status.Errored)

	// real captures, Claude Code 2.1.319: signed out, and an API error from a local fixture
	for name, pane := range map[string]string{
		"signed out": "❯ Say hello.\n  ⎿ \u00a0Not logged in · Please run /login\n\n✻ Crunched for 0s · done 10:36 PM\n\n" +
			"────\n❯ \n────\n  ⏵⏵ auto mode on (shift+tab to cycle)                    Not logged in · Run /login",
		"api error": "❯ Say hello.\n\n● API Error: 400 Review fixture: invalid request\n\n✻ Cooked for 0s · done 6:30 PM\n\n────\n❯ \n────",
		"under a status row": "❯ Say hello.\n  ⎿  Not logged in · Please run /login\n✻ Cogitated for 0s · done 10:40 PM\n" +
			"● full  $0.00  last $0.00  0s                         Review  Audit  Board  Details [-]\n" +
			"────\n❯ \n────\n  ⏵⏵ auto mode on (shift+tab to cycle)                      Not logged in · Run /login",
	} {
		for _, acked := range []bool{false, true} {
			sess.Acked = acked
			if got := deriveStatus(t, m, sess, pane, true); got != status.Errored {
				t.Fatalf("%s, acked=%v: failed turn = %q, want errored", name, acked, got)
			}
		}
	}

	sess.Acked = false
	writeHookStatus(t, m, sess.ID, status.Working)
	starting := "❯ Say hello.\n\n✻ Actioning… (running UserPromptSubmit hook · 0s)\n\n" +
		"────\n❯ \n────\n  ⏵⏵ auto mode on (shift+tab to cycle) · esc to interrupt\n                    Not logged in · Run /login"
	if got := deriveStatus(t, m, sess, starting, true); got != status.Working {
		t.Fatalf("next prompt after the failure = %q, want working", got)
	}
	writeHookStatus(t, m, sess.ID, status.Finished)
	done := "❯ Say hello.\n⏺ Hello.\n\n✻ Worked for 2s\n\n────\n❯ \n────"
	if got := deriveStatus(t, m, sess, done, true); got != status.Finished {
		t.Fatalf("next turn's Stop after the failure = %q, want finished", got)
	}
}

// The turn that launched a background agent ends on a wait line, and the
// agent's report wakes the main agent while the agent still runs, so that
// turn prints no summary of its own. Once the agent ends the hook holds the
// last Stop's finished, which the stale wait line must not overrule.
func TestHookFinishedHoldsOnceBackgroundAgentsEnd(t *testing.T) {
	m := buildModel(t)
	defaultEngine(t, m)
	reportThroughHooks(t, m, "claude")
	sess := store.Session{ID: "hooked-drained", Tool: "claude", Status: status.Working}
	writeHookStatus(t, m, sess.ID, status.Finished)

	// real captures, Claude Code 2.1.322
	wait := "● Agent(Run three sleeps)\n  ⎿  Backgrounded agent (↓ to manage · ctrl+o to expand)\n\n● launched\n\n" +
		"✻ Waiting for 1 background agent to finish\n\n"
	rest := "────\n❯ Is the agent done yet?\n────\n  -- INSERT -- ⏵⏵ auto mode on (shift+tab to cycle)"
	running := wait + rest + "\n  ● main\n  ◯ general-purpose  Running sleep 20 in Bash      32s · ↓ 34.8k tokens"
	ended := wait + "› Message from @general-purpose (ctrl+o to expand)\n\n" +
		"● The background agent finished and reported \"bg done\". It ran the sleep 20 command three times.\n\n" +
		"● Agent \"Run three sleeps\" finished · 1m 7s\n\n" +
		"● full  $0.22  last $0.04  8s                                Review  Audit  Board  Details [-]\n\n" + rest

	if got := deriveStatus(t, m, sess, running, true); got != status.Working {
		t.Fatalf("agent still running = %q, want working", got)
	}
	if got := deriveStatus(t, m, sess, ended, true); got != status.Finished {
		t.Fatalf("agent ended = %q, want finished", got)
	}
	sess.Acked = true
	if got := deriveStatus(t, m, sess, ended, true); got != status.Idle {
		t.Fatalf("agent ended, acked = %q, want idle", got)
	}
}

// The Notification hook writes waiting while a dialog is open, and Esc
// closes it without Stop or PostToolUse. The user dismissed it, so once no
// dialog is on screen the stale waiting reads idle, even though Claude's
// closing line carries a question mark.
func TestHookWaitingYieldsOnceTheDialogIsDismissed(t *testing.T) {
	m := buildModel(t)
	defaultEngine(t, m)
	reportThroughHooks(t, m, "claude")
	sess := store.Session{ID: "hooked-dismissed", Tool: "claude", Status: status.Waiting}
	writeHookStatus(t, m, sess.ID, status.Waiting)

	// real captures, Claude Code 2.1.322
	ask := "❯ Run the Bash command: touch esc-probe.txt\n● Creating empty file esc-probe.txt\n  ⎿  $ touch esc-probe.txt\n────\n" +
		" Bash command\n Create empty file esc-probe.txt\n touch esc-probe.txt\n Do you want to proceed?\n ❯ 1. Yes\n" +
		"   2. Yes, and always allow access to /tmp/work from this project\n   4. No\n Esc to cancel · Tab to amend"
	if got := deriveStatus(t, m, sess, ask, true); got != status.Waiting {
		t.Fatalf("open permission prompt = %q, want waiting", got)
	}
	composer := "────\n❯ \n────\n  -- INSERT -- ⏸ manual mode on"
	for name, pane := range map[string]string{
		"permission prompt": "❯ Run the Bash command: touch esc-probe.txt\n  Ran 1 shell command\n" +
			"  ⎿  Interrupted · What should Claude do instead?\n✻ Baked for 2s · done 22:11\n" + composer,
		"question dialog": "❯ Use the AskUserQuestion tool to ask me which color I prefer: red, green or blue.\n" +
			"● User declined to answer questions\n  ⎿  · Which color do you prefer? (Red / Green / Blue)\n" +
			"✻ Cogitated for 1s · done 22:12\n" +
			"● full  $0.09  last $0.01  4s                                Review  Audit  Board  Details [-]\n" + composer,
	} {
		if got := deriveStatus(t, m, sess, pane, true); got != status.Idle {
			t.Fatalf("%s dismissed with Esc = %q, want idle", name, got)
		}
	}
}

// An MCP server's elicitation dialog waits on the user like a permission
// ask, so a waiting hook holds while one is open.
func TestHookWaitingHoldsOverAnMCPElicitation(t *testing.T) {
	m := buildModel(t)
	defaultEngine(t, m)
	reportThroughHooks(t, m, "claude")
	sess := store.Session{ID: "hooked-elicit", Tool: "claude", Status: status.Waiting}
	writeHookStatus(t, m, sess.ID, status.Waiting)

	// real captures, Claude Code 2.1.332
	turn := "❯ Call the mcp__elicit__ask_name tool once, then reply with what it returned.\n● Calling elicit · 15s…\n────\n" +
		"  MCP server “elicit” requests your input\n  What name should I use?\n"
	for name, pane := range map[string]string{
		"text field": turn + "  ❯ * Name: Type something…\n    Accept    Decline\n" +
			"  Esc to cancel · ↑/↓ to navigate · Backspace to unset",
		"accept button": turn + "    * Name: not set\n  ❯ Accept    Decline\n  Esc to cancel · ↑/↓ to navigate",
		// a narrow pane wraps the header on the default renderer, 44 columns
		"wrapped header": "❯ Call the ask_name tool of the elicit-form\n  -server-with-a-rather-long-name MCP\n" +
			"  server once, then reply with what it\n  returned.\n" +
			"● Calling elicit-form-server-with-a-rather-l\n  ong-name… (ctrl+o to expand)\n────\n" +
			"  MCP server “elicit-form-server-with-a-ra\n  ther-long-name” requests your input\n" +
			"  What name should I use?\n  ❯ * Name: Type something…\n    Accept    Decline\n" +
			"  Esc to cancel · ↑/↓ to navigate ·\n  Backspace to unset",
		// and cuts it short on the fullscreen one, 24 columns
		"cut header": "❯ Call the ask_name\n  tool of the\n  elicit-form-server-wi\n  th-a-rather-long-name\n" +
			"  MCP server once,\n  then reply with what\n  it returned.\n" +
			"  Calling\n  elicit-form-server-wit\n  h-a-rather-long-name ·\n  6m 41s…\n────\n" +
			"  MCP server “…” requ…\n  What name should I\n  use?\n  ❯ * Nam: Type somet…\n      e\n" +
			"    Accept    Decline\n  Esc to cancel · ↑/↓\n  to navigate ·\n  Backspace to unset",
		"url to open": "❯ Call the open_page tool of the elicit-form-server-with-a-rather-long-name MCP server once,\n" +
			"  then reply with what it returned.\n  Calling elicit-form-server-with-a-rather-long-name… (ctrl+o to expand)\n────\n" +
			"  MCP server “elicit-form-server-with-a-rather-long-name” wants to open a URL\n" +
			"  Sign in to continue\n  https://example.com/signin\n  ❯ Accept    Decline\n  Esc to cancel · ←/→ to switch",
	} {
		if got := deriveStatus(t, m, sess, pane, true); got != status.Waiting {
			t.Fatalf("elicitation dialog, %s = %q, want waiting", name, got)
		}
	}
}

// Claude Code 2.1.339 and 2.1.341 redrew its dialogs. A waiting hook rests
// once no rule sees one, so each screen must trip a rule, which also keeps a
// queued message from being typed into it.
func TestHookWaitingHoldsOverRedrawnClaudeDialogs(t *testing.T) {
	m := buildModel(t)
	defaultEngine(t, m)
	reportThroughHooks(t, m, "claude")
	sess := store.Session{ID: "hooked-redrawn", Tool: "claude", Status: status.Waiting}
	writeHookStatus(t, m, sess.ID, status.Waiting)

	// real captures, Claude Code 2.1.346
	ask := "❯ Ask me about pets.\n────\n"
	for name, pane := range map[string]string{
		"question": ask + "  Ask · Pet\n\n  Cats or dogs?\n  ❯ 1. Cats\n       Choose cats\n    2. Dogs\n" +
			"    3. Type something else\n\n  ↑/↓ to navigate · enter to select · esc to cancel",
		"free text": ask + "  Ask · Pet\n\n  Cats or dogs?\n    1. Cats\n    2. Dogs\n  ❯ 3. maybe birds\n\n" +
			"  -- INSERT -- · ↑/↓ to navigate · enter to submit · ctrl+g to edit in Nvim",
		"several questions": ask + "  Ask  Pet ✔   Colors   Size   Submit\n\n  Which colors do you like?\n  ❯ 1. [ ] Red\n" +
			"    2. [ ] Green\n       Next\n\n  ↑/↓ to navigate · ←/→ to switch · space to toggle · esc to cancel",
		"in plan mode": ask + "  Planning: /home/dev/.claude/plans/plan-create-a-file-dreamy-octopus-of-53df0f66-124e\n" +
			"  -4ca616e4f033.md\n\n  Ask · Pet\n\n  Cats or dogs?\n  ❯ 1. Cats\n    2. Dogs",
		"fullscreen plan": "❯ Plan it.\n  ⎿  /plan to preview\n▔▔▔▔▔▔▔▔\n   Ready to code?\n\n   Here is Claude's plan:\n" +
			"   1. Create a.txt\n  ────\n   Would you like to proceed?\n\n   ❯ 1. Yes, and use auto mode\n" +
			"     2. Yes, manually approve edits\n\n   ctrl+g to edit in Nvim · plan.md · esc to cancel",
		"folder trust": "────\n Accessing workspace:\n\n /tmp/work\n\n Quick safety check: Is this a project you created or one you trust?\n\n" +
			" ❯ No, exit\n   Yes, I trust this folder\n\n enter to confirm · esc to cancel",
	} {
		if got := deriveStatus(t, m, sess, pane, true); got != status.Waiting {
			t.Errorf("%s = %q, want waiting", name, got)
		}
		if got := m.poller.engine.TypingHold("claude", pane); got != status.Waiting {
			t.Errorf("%s holds typing as %q, want waiting", name, got)
		}
	}
}

// A redesign can draw a dialog no rule knows. It still replaces the input
// box, so a waiting hook holds and nothing is typed into it. Shell mode
// keeps the box but runs whatever it is handed, so it holds typing too,
// empty or not.
func TestHookWaitingHoldsWhileTheInputBoxIsGone(t *testing.T) {
	m := buildModel(t)
	defaultEngine(t, m)
	reportThroughHooks(t, m, "claude")
	sess := store.Session{ID: "hooked-unknown", Tool: "claude", Status: status.Waiting}
	writeHookStatus(t, m, sess.ID, status.Waiting)

	// real captures, Claude Code 2.1.347
	turn := "❯ Check the shell.\n● Run ! echo hi.\n! echo hi\n  ⎿  hi\n● The shell check ran and printed hi.\n✻ Worked for 2s · done 22:09\n"
	for name, pane := range map[string]string{
		"model picker": turn + "▔▔▔▔\n  Select model\n  Your pick is the default for new sessions.\n" +
			"    1.  Default (recommended)  Opus 5.5\n  ❯ 5.  Haiku 5.5 ✔            Fastest for quick answers\n" +
			"  ◐ Medium effort (default) ←/→ to adjust\n  ↑/↓ to navigate · s to use this session only · enter to save · esc to cancel",
		"transcript view": turn + "────\n  Showing detailed transcript · ctrl+o to toggle · ? for shortcuts      verbose",
	} {
		if got := deriveStatus(t, m, sess, pane, true); got != status.Waiting {
			t.Errorf("%s = %q, want waiting", name, got)
		}
		if got := m.poller.engine.TypingHold("claude", pane); got != status.Waiting {
			t.Errorf("%s holds typing as %q, want waiting", name, got)
		}
	}
	for name, row := range map[string]string{"empty": `! Try "refactor <filepath>"`, "drafted": "! git p"} {
		pane := turn + "────\n" + row + "\n────\n  -- INSERT -- ! for shell mode"
		if got := m.poller.engine.TypingHold("claude", pane); got == "" {
			t.Errorf("%s shell mode composer takes typing", name)
		}
	}
	composer := turn + "────\n❯ \n────\n  -- INSERT -- ⏸ manual mode on"
	if got := deriveStatus(t, m, sess, composer, true); got != status.Idle {
		t.Errorf("composer back = %q, want idle", got)
	}
	if got := m.poller.engine.TypingHold("claude", composer); got != "" {
		t.Errorf("composer back holds typing as %q", got)
	}
}

// A reply quoting a dialog sits at the dialog's own indent, but under its
// bullet rather than the dialog's top border, so the turn still runs.
func TestQuotedDialogIsNoDialog(t *testing.T) {
	m := buildModel(t)
	defaultEngine(t, m)
	reportThroughHooks(t, m, "claude")
	sess := store.Session{ID: "hooked-quote", Tool: "claude", Status: status.Finished}
	writeHookStatus(t, m, sess.ID, status.Finished)

	for name, quote := range map[string]string{
		"elicitation header": "  MCP server “elicit” requests your input",
		"question title":     "  Ask · Pet",
		"question tabs":      "  Ask  Pet ✔   Colors   Size   Submit",
		"fullscreen plan":    "   Ready to code?",
		"key hint":           "  enter to confirm · esc to cancel",
	} {
		// real capture with the elicitation header, Claude Code 2.1.332, while
		// its Stop hooks run
		pane := "❯ Write a code block holding a dialog's line, then run du -s /usr/share\n" +
			"  Listed 1 directory\n● Here is the required line, followed by the disk usage check.\n" +
			quote + "\n  du -s /usr/share reports 1,788,208 units for /usr/share.\n" +
			"✢ Creating… (running Stop hooks… 2/3 · 4s · ↓ 176 tokens)\n────\n❯ \n────\n  -- INSERT -- ⏵⏵ auto mode on"
		if got := deriveStatus(t, m, sess, pane, true); got != status.Working {
			t.Errorf("quoted %s = %q, want working", name, got)
		}
	}
}

// Esc before the Notification hook fires, or during a running turn, leaves
// the hook at working: no Stop follows. The user cut the turn short, so
// it reads idle, with or without a band row the rules cannot read.
func TestHookWorkingYieldsWhenEscCutsTheTurnShort(t *testing.T) {
	m := buildModel(t)
	defaultEngine(t, m)
	reportThroughHooks(t, m, "claude")
	sess := store.Session{ID: "hooked-cut", Tool: "claude", Status: status.Working}
	writeHookStatus(t, m, sess.ID, status.Working)

	// real capture, Claude Code 2.1.322
	cut := "❯ Run the Bash command: touch esc-probe2.txt\n  ⎿  16 skills available\n  Ran 1 shell command\n" +
		"  ⎿  Interrupted · What should Claude do instead?\n✻ Baked for 1s · done 22:19\n"
	band := "● full  $0.11  last $0.02  5s                                Review  Audit  Board  Details [-]\n"
	composer := "────\n❯ \n────\n  -- INSERT -- ⏸ manual mode on"
	declined := "❯ Use the AskUserQuestion tool to ask me which color I prefer: red, green or blue.\n" +
		"● User declined to answer questions\n  ⎿  · Which color do you prefer? (Red / Green / Blue)\n✻ Cogitated for 1s · done 22:12\n"
	for name, pane := range map[string]string{
		"interrupt":           cut + composer,
		"interrupt over band": cut + band + composer,
		"declined question":   declined + band + composer,
		// real capture, Claude Code 2.1.346
		"declined redrawn question": "❯ Ask me about pets.\n● Declined to answer Claude's questions:\n" +
			"  ⎿  · Cats or dogs? (Cats / Dogs)\n" + composer,
	} {
		if got := deriveStatus(t, m, sess, pane, true); got != status.Idle {
			t.Fatalf("%s = %q, want idle", name, got)
		}
	}

	next := cut + "❯ Try again\n✻ Drizzling… (3s · thinking)\n" + composer
	if got := deriveStatus(t, m, sess, next, true); got != status.Working {
		t.Fatalf("a new turn under an older interrupt = %q, want working", got)
	}
}

// SessionStart reports idle for a resumed conversation whatever it ended on,
// so an open question or a dialog on its screen still waits on the user. An
// interrupted turn does not, and neither does an old question under a launch
// prompt the agent has yet to take.
func TestHookIdleYieldsToAnOpenQuestion(t *testing.T) {
	m := buildModel(t)
	defaultEngine(t, m)
	reportThroughHooks(t, m, "claude")
	resumed := store.Session{ID: "hooked-resumed", Tool: "claude", Status: status.Starting, LastPrompt: "Plan it.", AgentLaunchedAt: time.Now()}
	prompted := store.Session{ID: "hooked-prompted", Tool: "claude", Status: status.Starting, LaunchPrompt: "Go on."}
	writeHookStatus(t, m, resumed.ID, status.Idle)
	writeHookStatus(t, m, prompted.ID, status.Idle)

	composer := "────\n❯ \n────\n  ⏵⏵ auto mode on (shift+tab to cycle)"
	note := "∷ Remote Control doesn’t show this conversation’s earlier messages on your other devices, because they may be\n" +
		"  from a different account or organization.\n"
	question := "❯ Plan it.\n⏺ The plan is ready. Shall I go on?\n\n✻ Baked for 9s · done 22:19\n"
	dialog := "────\n  Ask · Pet\n\n  Cats or dogs?\n  ❯ 1. Cats\n    2. Dogs\n\n  enter to select · esc to cancel"
	for _, tc := range []struct {
		name, pane, want string
		sess             store.Session
	}{
		{"question", question + composer, status.Waiting, resumed},
		{"question over a notice", question + note + composer, status.Waiting, resumed},
		{"no question", "❯ Plan it.\n⏺ The plan is ready.\n\n✻ Baked for 9s · done 22:19\n" + note + composer, status.Idle, resumed},
		{"new session", " ▐▛███▛█   Claude Code v2.1.357\n" + composer, status.Idle, resumed},
		{"interrupted turn", "❯ Plan it.\n  ⎿  Interrupted · What should Claude do instead?\n" + composer, status.Idle, resumed},
		{"dialog", question + dialog, status.Waiting, resumed},
		{"old question under a launch prompt", question + composer, status.Idle, prompted},
		{"dialog before the launch prompt", question + dialog, status.Waiting, prompted},
	} {
		if got := deriveStatus(t, m, tc.sess, tc.pane, true); got != tc.want {
			t.Errorf("%s = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// Text that only reads like a failure, in a tool result, a quote or a
// submitted prompt, must not turn a successful turn errored.
func TestHookFinishedHoldsOverQuotedSignedOutText(t *testing.T) {
	m := buildModel(t)
	defaultEngine(t, m)
	reportThroughHooks(t, m, "claude")
	sess := store.Session{ID: "hooked-quoted", Tool: "claude", Status: status.Working}
	writeHookStatus(t, m, sess.ID, status.Finished)

	for name, pane := range map[string]string{
		"tool result":      "❯ Print the login message.\n⏺ Bash(printf ...)\n  ⎿  Not logged in · Please run /login\n✻ Worked for 2s\n────\n❯ \n────",
		"indented quote":   "❯ What does the footer say?\n⏺ It reads:\n  Not logged in · Run /login\n✻ Worked for 2s\n────\n❯ \n────",
		"multiline prompt": "❯ Explain this footer:\n    Not logged in · Run /login\n⏺ It means the CLI has no account.\n✻ Worked for 2s\n────\n❯ \n────",
	} {
		if got := deriveStatus(t, m, sess, pane, true); got != status.Finished {
			t.Fatalf("%s: successful turn = %q, want finished", name, got)
		}
	}
}

// Claude Code fires no hook after a prompt a UserPromptSubmit hook blocks,
// so the submit's report cannot say the turn runs. The pane does: the
// check's spinner reads working, and the blocked prompt back in the
// composer reads at rest once the pane goes quiet. Frames are real
// captures, Claude Code 2.1.335.
func TestHookSubmittedLeavesTheVerdictToThePane(t *testing.T) {
	disableQuietEndGrace(t)
	m := buildModel(t)
	defaultEngine(t, m)
	reportThroughHooks(t, m, "claude")
	sess := store.Session{ID: "hooked-blocked", Tool: "claude", Status: status.Working}
	writeHookStatus(t, m, sess.ID, hooks.Submitted)

	checking := claudeFrame(t, "checking")
	seedRegionHash(t, m, sess, checking)
	if got := deriveStatus(t, m, sess, checking, true); got != status.Working {
		t.Fatalf("a submit hook still checking = %q, want working", got)
	}
	blocked := claudeFrame(t, "blocked")
	seedRegionHash(t, m, sess, blocked)
	if got := deriveStatus(t, m, sess, blocked, true); got != status.Finished {
		t.Fatalf("a quiet pane after the hook blocked the prompt = %q, want finished", got)
	}

	writeHookStatus(t, m, sess.ID, status.Working)
	if got := deriveStatus(t, m, sess, blocked, true); got != status.Working {
		t.Fatalf("a turn event over the same pane = %q, want the hook's working", got)
	}
}

func claudeFrame(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(composerDir("claude", "2.1.335"), name+".txt"))
	testenv.Must(t, err)
	return string(raw)
}

// Compaction fires no turn hook, and a draft in the composer hides the
// "esc to interrupt" footer, which leaves the spinner row as the only sign
// of work. Unread, its ticking timer flapped the session and re-notified.
func TestCompactionWithADraftStaysWorking(t *testing.T) {
	m := buildModel(t)
	defaultEngine(t, m)
	reportThroughHooks(t, m, "claude")
	sess := store.Session{ID: "hooked-compacting", Tool: "claude", Status: status.Finished}
	writeHookStatus(t, m, sess.ID, status.Finished)

	// real captures, Claude Code 2.1.353
	for _, spinner := range []string{
		"✳ Running PreCompact hooks… (running PreCompact hook · 0s)",
		"✽ Compacting conversation… (0s)",
		"✽ Compacting conversation… (23s · ↓ 1.6k tokens)",
	} {
		pane := "❯ Get ready to compact.\n⏺ Ready.\n\n✻ Crunched for 2s · done 6:50 PM\n\n❯ /compact\n\n" + spinner +
			"\n  ⎿  Tip: Use /voice for push-to-talk dictation\n\n────\n❯ fix the gaps\n────\n  ⏵⏵ bypass permissions on (shift+tab to cycle)"
		if got := deriveStatus(t, m, sess, pane, true); got != status.Working {
			t.Errorf("%s = %q, want working", spinner, got)
		}
	}
	done := "∷ Conversation compacted (ctrl+o to see the summary)\n\n❯ /compact\n  ⎿  Compacted (ctrl+o to see full summary)\n\n────\n❯ fix the gaps\n────"
	if got := deriveStatus(t, m, sess, done, true); got != status.Finished {
		t.Errorf("compacted = %q, want finished", got)
	}
}
