package execution

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/hooks"
	"github.com/YoanWai/agent-manager/internal/sessioncmd"
	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/store"
	"github.com/YoanWai/agent-manager/internal/testenv"
	"github.com/google/uuid"
)

// A UserPromptSubmit hook that takes longer than the submit check leaves the
// composer empty while it runs, so the check sees the paste leave. Claude
// Code puts a prompt the hook blocks back into the composer and fires no
// hook event after it. The message must never read delivered, and the
// session must come back to rest instead of reading working for good.
func TestInboxRecordsAMessageASlowSubmitHookBlocksAsUnsubmitted(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	m := buildModel(t)
	sess := restingHookedSession(t, m, "claude-slow-hook")
	sender := senderSession(t, m)
	id := sendFrom(t, m, sender, sess.ID, "BLOCKME rebase on main\nthen run the suite")

	seen := pollMessage(t, m, sess.ID, sender, id, "unsubmitted")
	if !slices.Contains(seen, "submitted") {
		t.Fatalf("fixture no longer reproduces the hazard: the check must outlast the submit check, states seen %v", seen)
	}
	if slices.Contains(seen, "delivered") {
		t.Fatalf("a message a hook blocked read delivered on the way, states seen %v", seen)
	}
	state := messageStatus(t, m, sender, id)
	if state.DeliveredAt != "" || !strings.Contains(state.Reason, "without reporting a turn") {
		t.Fatalf("a message a hook blocked reads %q", sessioncmd.FormatMessageState(state))
	}
	if composerHoldsPaste(t, m, sess.ID) == "" {
		t.Fatal("fixture no longer reproduces the hazard: the blocked paste must be back in the composer")
	}
	assertSessionAtRest(t, m, sess.ID)
}

// The same block, reported by a manager started while the message waited on
// its turn, as after a restart: the wait lives in the store, not in the
// manager that typed the message in.
func TestInboxSettlesABlockedMessageAcrossAManagerRestart(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	m := buildModel(t)
	sess := restingHookedSession(t, m, "claude-slow-hook")
	sender := senderSession(t, m)
	id := sendFrom(t, m, sender, sess.ID, "BLOCKME rebase on main\nthen run the suite")

	pollMessage(t, m, sess.ID, sender, id, "submitted")
	m.poller = New(Dependencies{Store: m.store, TMux: m.tmux, Engine: m.poller.engine, Hooks: m.hooks, Git: m.gitDrv}, OptionsFromConfig(m.cfg))
	if seen := pollMessage(t, m, sess.ID, sender, id, "unsubmitted"); slices.Contains(seen, "delivered") || slices.Contains(seen, "dropped") {
		t.Fatalf("the restarted manager settled a blocked message through %v", seen)
	}
	assertSessionAtRest(t, m, sess.ID)
}

// A fast hook puts the paste back before the submit check sees it leave. The
// paste is retried, refused each time, and recorded unsubmitted.
func TestInboxRecordsAMessageAFastSubmitHookBlocksAsUnsubmitted(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	m := buildModel(t)
	sess := restingHookedSession(t, m, "claude-fast-hook")
	sender := senderSession(t, m)
	id := sendFrom(t, m, sender, sess.ID, "BLOCKME rebase on main\nthen run the suite")

	if seen := pollMessage(t, m, sess.ID, sender, id, "unsubmitted"); slices.Contains(seen, "delivered") {
		t.Fatalf("a message a hook blocked read delivered on the way, states seen %v", seen)
	}
	if composerHoldsPaste(t, m, sess.ID) == "" {
		t.Fatal("fixture no longer reproduces the hazard: the blocked paste must be back in the composer")
	}
	assertSessionAtRest(t, m, sess.ID)
}

// A slow hook that lets the prompt through reads submitted while it checks
// and delivered once the turn reports, stamped with the time it was sent.
func TestInboxDeliversAMessageASlowSubmitHookPasses(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	m := buildModel(t)
	sess := restingHookedSession(t, m, "claude-slow-hook")
	sender := senderSession(t, m)
	before := time.Now()
	id := sendFrom(t, m, sender, sess.ID, "rebase on main\nthen run the suite")

	pollMessage(t, m, sess.ID, sender, id, "submitted")
	checking := time.Now()
	if state := messageStatus(t, m, sender, id); state.DeliveredAt != "" {
		t.Fatalf("a message still waiting on its turn reads %q", sessioncmd.FormatMessageState(state))
	}
	if seen := pollMessage(t, m, sess.ID, sender, id, "delivered"); slices.Contains(seen, "unsubmitted") {
		t.Fatalf("a message the hook let through settled through %v", seen)
	}
	msg, err := m.store.Message(id, sender)
	testenv.Must(t, err)
	if msg.DeliveredAt.Before(before) || msg.DeliveredAt.After(checking) {
		t.Fatalf("delivered at %s, sent between %s and %s", msg.DeliveredAt, before, checking)
	}
	settledPane(t, m, sess.ID, "Reply from stand-in.")
	pollSession(t, m, sess.ID, status.Finished)
}

// An end asked for while a message waits on its turn holds the next message,
// not the verdict on that one: it still settles before the session ends.
func TestInboxSettlesASubmittedMessageWhileAnEndIsPending(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	m := buildModel(t)
	sess := restingHookedSession(t, m, "claude-slow-hook")
	sender := senderSession(t, m)
	id := sendFrom(t, m, sender, sess.ID, "rebase on main\nthen run the suite")

	pollMessage(t, m, sess.ID, sender, id, "submitted")
	testenv.Must(t, m.store.RequestAfterTurn(sess.ID, store.AfterTurnArchive, time.Now()))
	next := sendFrom(t, m, sender, sess.ID, "then open a PR")
	pollMessage(t, m, sess.ID, sender, id, "delivered")
	if behind, err := m.store.Message(next, sender); err != nil || !behind.ClaimedAt.IsZero() {
		t.Fatalf("a message was typed into a session waiting to end: %+v, %v", behind, err)
	}
}

func submittedMessage(t *testing.T, m *harness) (store.Session, store.InboxMessage) {
	t.Helper()
	reportThroughHooks(t, m, "claude")
	sess := store.Session{ID: uuid.NewString()[:8], Name: "worker", Tool: "claude", Cwd: t.TempDir(), Status: status.Working, CreatedAt: time.Now()}
	testenv.Must(t, m.store.CreateSession(sess))
	sender := senderSession(t, m)
	id := sendFrom(t, m, sender, sess.ID, "rebase on main")
	sent := time.Now()
	if claimed, err := m.store.ClaimMessage(id, sent); err != nil || !claimed {
		t.Fatalf("ClaimMessage: %v, %v", claimed, err)
	}
	testenv.Must(t, m.store.MarkSubmitted(id, sent))
	msg, err := m.store.Message(id, sender)
	testenv.Must(t, err)
	return sess, msg
}

// Another manager can have pressed Enter without recording the submit
// when this one sees the recipient end. A dead pane can't drain a queue.
func TestEndWaitsForAnInflightClaimEvenWithoutAPane(t *testing.T) {
	for _, step := range []string{"submit", "abandon"} {
		t.Run(step, func(t *testing.T) {
			m := buildModel(t)
			reportThroughHooks(t, m, "claude")
			sess := store.Session{ID: "worker01", Tool: "claude", Cwd: t.TempDir(), Status: status.Working}
			testenv.Must(t, m.store.CreateSession(sess))
			sender := senderSession(t, m)
			id := sendFrom(t, m, sender, sess.ID, "run tests")
			peer, err := store.Open(m.dbPath)
			testenv.Must(t, err)
			defer peer.Close()
			at := time.Now()
			if step == "abandon" {
				at = at.Add(-2 * inboxClaimGrace)
			}
			if claimed, err := peer.ClaimMessage(id, at); err != nil || !claimed {
				t.Fatalf("claim = %v, %v", claimed, err)
			}
			testenv.Must(t, m.store.RequestAfterTurn(sess.ID, store.AfterTurnArchive, time.Now()))
			result := m.poller.Step()
			if slices.Contains(result.Snapshot.TurnsEnded, sess.ID) {
				t.Fatal("archive overtook an unsettled claim")
			}
			want := "delivered"
			if step == "abandon" {
				want = "unsubmitted"
				if result.Err == nil || !strings.Contains(result.Err.Error(), "marked unsubmitted") {
					t.Fatalf("abandoned send: %v", result.Err)
				}
			} else {
				testenv.Must(t, result.Err)
				writeHookStatus(t, m, sess.ID, status.Finished)
			}
			testenv.Must(t, peer.MarkSubmitted(id, at))
			result = m.poller.Step()
			testenv.Must(t, result.Err)
			if got := messageStatus(t, m, sender, id); got.State != want || !slices.Contains(result.Snapshot.TurnsEnded, sess.ID) {
				t.Fatalf("receipt=%q want %q, ended=%v", got.State, want, result.Snapshot.TurnsEnded)
			}
		})
	}
}

func TestEndSettlesASubmittedMessageEvenIfThePaneIsGone(t *testing.T) {
	for _, tc := range []struct {
		report, want string
		relaunched   bool
	}{
		{hooks.Submitted, "unsubmitted", false},
		{status.Finished, "delivered", false},
		{status.Working, "unsubmitted", true},
	} {
		t.Run(tc.report, func(t *testing.T) {
			m := buildModel(t)
			sess, msg := submittedMessage(t, m)
			if tc.relaunched {
				testenv.Must(t, m.store.SetAgentLaunchedAt(sess.ID, msg.SubmittedAt.Add(time.Second)))
			}
			writeHookStatus(t, m, sess.ID, tc.report)
			testenv.Must(t, m.store.RequestAfterTurn(sess.ID, store.AfterTurnArchive, msg.SubmittedAt.Add(2*time.Second)))
			result := m.poller.Step()
			if result.Err != nil && strings.Contains(result.Err.Error(), "without reporting a turn") {
				result = m.poller.Step()
			}
			testenv.Must(t, result.Err)
			if !slices.Contains(result.Snapshot.TurnsEnded, sess.ID) {
				t.Fatalf("the agent never ended: %+v", result.Snapshot.TurnsEnded)
			}
			if got := messageStatus(t, m, msg.SenderID, msg.ID); got.State != tc.want {
				t.Fatalf("receipt when teardown can delete the report = %q, want %s", got.State, tc.want)
			}
		})
	}
}

// A revive can start writing hooks before it records the new launch.
func TestOldPollCannotUseARevivedAgentsTurn(t *testing.T) {
	for _, stage := range []string{"creating", "recorded"} {
		t.Run(stage, func(t *testing.T) {
			m := buildModel(t)
			sess, msg := submittedMessage(t, m)
			testenv.Must(t, m.store.RequestAfterTurn(sess.ID, store.AfterTurnKill, msg.SubmittedAt.Add(time.Second)))
			listed, err := m.store.Get(sess.ID)
			testenv.Must(t, err)
			if stored, _, _, err := m.store.UpdateStatusOnSocket(listed, status.Dead, ""); err != nil || stored != status.Dead {
				t.Fatalf("record dead pane: stored=%q err=%v", stored, err)
			}
			release, err := m.store.LockSessionRun(sess.ID)
			testenv.Must(t, err)
			writeHookStatus(t, m, sess.ID, status.Working)
			testenv.Must(t, m.store.SetLastPrompt(sess.ID, "new task"))
			if stage == "recorded" {
				sess.AgentLaunchedAt = msg.SubmittedAt.Add(2 * time.Second)
				testenv.Must(t, m.store.SetAgentLaunchedAt(sess.ID, sess.AgentLaunchedAt))
				testenv.Must(t, m.store.UpdateStatus(sess.ID, status.Starting))
				release()
			} else {
				defer release()
			}

			if due, err := m.poller.afterTurnDue(listed, status.Dead); err != nil || due {
				t.Errorf("stale end: due=%v err=%v", due, err)
			}
			if _, err := m.poller.maybeDeliverInbox(listed, "", status.Working, true); err != nil {
				t.Fatal(err)
			}
			current, err := m.store.Get(sess.ID)
			testenv.Must(t, err)
			if state := messageStatus(t, m, msg.SenderID, msg.ID); state.State != "submitted" || current.LastPrompt != "new task" {
				t.Fatalf("old poll left receipt %q and prompt %q", state.State, current.LastPrompt)
			}
			// A fresh pass retires the old submit after a completed revive.
			if stage == "recorded" {
				_, err := m.poller.maybeDeliverInbox(current, "", status.Working, true)
				if err == nil || messageStatus(t, m, msg.SenderID, msg.ID).State != "unsubmitted" {
					t.Fatalf("new poll failed to retire the old submit: %v", err)
				}
			}
		})
	}
}

func TestSubmitPreparationFailureReleasesTheUnsentClaim(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	if os.Geteuid() == 0 {
		t.Skip("root can remove a file in a read-only directory")
	}
	m := buildModel(t)
	sess := restingHookedSession(t, m, "claude-fast-hook")
	sender := senderSession(t, m)
	id := sendFrom(t, m, sender, sess.ID, "rebase on main")
	pane, err := m.tmux.CapturePane(sess.ID)
	testenv.Must(t, err)
	writeHookStatus(t, m, sess.ID, hooks.Submitted)
	dir := filepath.Dir(m.hooks.StatusFile(sess.ID))
	testenv.Must(t, os.Chmod(dir, 0o500))
	defer os.Chmod(dir, 0o700)
	if sent, err := m.poller.maybeDeliverInbox(sess, pane, status.Idle, true); sent || !errors.Is(err, os.ErrPermission) {
		t.Fatalf("delivery without permission to clear the hook: %v, %v", sent, err)
	}
	msg, err := m.store.Message(id, sender)
	testenv.Must(t, err)
	if !msg.ClaimedAt.IsZero() || !msg.DeliveredAt.IsZero() {
		t.Fatalf("failed preparation stranded the message: %+v", msg)
	}
}

// The session was listed before the end request. A refused claim must
// leave the last submit report for the send that follows cancellation.
func TestRefusedClaimPreservesTheSubmitReport(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	m := buildModel(t)
	sess := restingHookedSession(t, m, "claude-fast-hook")
	sender := senderSession(t, m)
	id := sendFrom(t, m, sender, sess.ID, "BLOCKME rebase on main")
	pane, err := m.tmux.CapturePane(sess.ID)
	testenv.Must(t, err)
	writeHookStatus(t, m, sess.ID, hooks.Submitted)
	testenv.Must(t, m.store.RequestAfterTurn(sess.ID, store.AfterTurnKill, time.Now()))
	if sent, err := m.poller.maybeDeliverInbox(sess, pane, status.Idle, true); sent || err != nil {
		t.Fatalf("delivery during end = %v, %v", sent, err)
	}
	if report, ok := m.hooks.Read(sess.ID); !ok || report.State != hooks.Submitted {
		t.Fatal("a refused claim cleared the previous submit report")
	}
	testenv.Must(t, m.store.ClearAfterTurn(sess.ID))
	if seen := pollMessage(t, m, sess.ID, sender, id, "unsubmitted"); slices.Contains(seen, "delivered") {
		t.Fatalf("a blocked prompt read delivered after cancel: %v", seen)
	}
}

// With no hook of the user's in the way the turn reports at once, and the
// message is delivered without ever reading unsubmitted.
func TestInboxDeliversAMessageAFastSubmitHookPasses(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	m := buildModel(t)
	sess := restingHookedSession(t, m, "claude-fast-hook")
	sender := senderSession(t, m)
	id := sendFrom(t, m, sender, sess.ID, "rebase on main\nthen run the suite")

	if seen := pollMessage(t, m, sess.ID, sender, id, "delivered"); slices.Contains(seen, "unsubmitted") {
		t.Fatalf("a message the session took settled through %v", seen)
	}
	settledPane(t, m, sess.ID, "Reply from stand-in.")
	pollSession(t, m, sess.ID, status.Finished)
}

// A session whose hooks wrote before but report nothing for this submit,
// as when its hooks were turned off since, is judged by its composer alone,
// the way a session without hooks is.
func TestInboxDeliversAMessageWhoseSubmitTheHooksNeverReport(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	m := buildModel(t)
	reportThroughHooks(t, m, "claude-plain")
	budget := automaticDeliveryTimeout
	automaticDeliveryTimeout = 3 * time.Second
	t.Cleanup(func() { automaticDeliveryTimeout = budget })
	sess := spawnedSession(t, m, "claude-plain")
	settledPane(t, m, sess.ID, "Try ")
	writeHookStatus(t, m, sess.ID, status.Finished)
	sender := senderSession(t, m)
	id := sendFrom(t, m, sender, sess.ID, "rebase on main\nthen run the suite")

	if seen := pollMessage(t, m, sess.ID, sender, id, "delivered"); slices.Contains(seen, "submitted") || slices.Contains(seen, "unsubmitted") {
		t.Fatalf("a message whose submit no hook reported settled through %v", seen)
	}
	if composerHoldsPaste(t, m, sess.ID) != "" {
		t.Fatal("fixture no longer submits the paste")
	}
}

// A message behind a blocked paste is held once the session comes to rest
// with that paste in its composer. Once the person clears it the composer
// is empty, and the next message goes in and is delivered.
func TestInboxDeliversTheNextMessageOnceABlockedPasteIsCleared(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	m := buildModel(t)
	sess := restingHookedSession(t, m, "claude-slow-hook")
	sender := senderSession(t, m)
	blocked := sendFrom(t, m, sender, sess.ID, "BLOCKME rebase on main\nthen run the suite")
	pollMessage(t, m, sess.ID, sender, blocked, "unsubmitted")

	next := sendFrom(t, m, sender, sess.ID, "then open the pull request")
	pollSession(t, m, sess.ID, status.Finished)
	if state := messageStatus(t, m, sender, next); state.State != "held" || !strings.Contains(state.Reason, "has text in its prompt") {
		t.Fatalf("a message behind the blocked paste reads %q", sessioncmd.FormatMessageState(state))
	}

	testenv.Must(t, m.tmux.SendKeys(sess.ID, "C-c"))
	if seen := pollMessage(t, m, sess.ID, sender, next, "delivered"); !slices.Contains(seen, "submitted") {
		t.Fatalf("the next message settled through %v", seen)
	}
	pollSession(t, m, sess.ID, status.Finished)
}

// What settles a submitted message is the hooks' report and the session's
// rest, on every platform: a turn event delivers it, a session still busy
// leaves it waiting, and one at rest or gone with no turn reported retires
// it as unsubmitted.
func TestASubmittedMessageSettlesOnATurnEventOrARestWithoutOne(t *testing.T) {
	for _, tc := range []struct {
		name, report, derived string
		alive                 bool
		want                  string
	}{
		{"a tool call", status.Working, status.Working, true, "delivered"},
		{"a prompt for permission", status.Waiting, status.Waiting, true, "delivered"},
		{"the end of the turn", status.Finished, status.Finished, true, "delivered"},
		{"a failed request", status.Errored, status.Errored, true, "delivered"},
		{"a check still running", hooks.Submitted, status.Working, true, "submitted"},
		{"a rest with no turn", hooks.Submitted, status.Finished, true, "unsubmitted"},
		{"a session restarted", status.Idle, status.Idle, true, "unsubmitted"},
		{"an agent gone", hooks.Submitted, status.Working, false, "unsubmitted"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := buildModel(t)
			sess, msg := submittedMessage(t, m)
			next := sendFrom(t, m, msg.SenderID, sess.ID, "then run the suite")
			writeHookStatus(t, m, sess.ID, tc.report)

			delivered, err := m.poller.maybeDeliverInbox(sess, "", tc.derived, tc.alive)
			if delivered || (err != nil) != (tc.want == "unsubmitted") {
				t.Fatalf("settling returned %v, %v", delivered, err)
			}
			if state := messageStatus(t, m, msg.SenderID, msg.ID); state.State != tc.want {
				t.Fatalf("the message reads %q, want %s", sessioncmd.FormatMessageState(state), tc.want)
			}
			if behind, err := m.store.Message(next, msg.SenderID); err != nil || !behind.ClaimedAt.IsZero() {
				t.Fatalf("the message behind it was typed in the same pass: %+v, %v", behind, err)
			}
		})
	}
}

// A filesystem that keeps file times to the second gives two reports
// written inside one second the same time. A submit after a blocked prompt
// writes the word already there, so the send is told of it by the report it
// cleared, not by the time.
func TestASubmitIsToldFromAnEarlierOneWrittenAtTheSameFileTime(t *testing.T) {
	m := buildModel(t)
	reportThroughHooks(t, m, "claude")
	sess := store.Session{ID: uuid.NewString()[:8], Name: "worker", Tool: "claude"}
	tick := time.Now().Truncate(time.Second)
	report := func(state string) {
		t.Helper()
		writeHookStatus(t, m, sess.ID, state)
		testenv.Must(t, os.Chtimes(m.hooks.StatusFile(sess.ID), tick, tick))
	}
	await := func(before hooks.Report) (hooks.Report, bool) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		return m.poller.awaitSubmitReport(ctx, sess, before)
	}

	report(hooks.Submitted)
	before, reporting, err := m.poller.submitBaseline(sess)
	if err != nil || !reporting {
		t.Fatalf("submitBaseline = %+v, %v, %v", before, reporting, err)
	}
	report(hooks.Submitted)
	if got, reported := await(before); !reported || got.State != hooks.Submitted {
		t.Fatalf("a submit written at the file time of the one before it went unseen: %+v, %v", got, reported)
	}

	// A whole turn inside one such second ends on the word it began from.
	// That goes unseen and is left to the composer, which reads a prompt the
	// session took as delivered.
	report(status.Finished)
	before, reporting, err = m.poller.submitBaseline(sess)
	if err != nil || !reporting || before.State != status.Finished {
		t.Fatalf("submitBaseline = %+v, %v, %v", before, reporting, err)
	}
	report(status.Finished)
	if got, reported := await(before); reported {
		t.Fatalf("a report equal to the one before the send read as new: %+v", got)
	}
}

// restingHookedSession starts a hooked Claude Code stand-in and polls until
// the manager reads it at rest with its first frame drawn.
func restingHookedSession(t *testing.T, m *harness, tool string) store.Session {
	t.Helper()
	sess := spawnedSession(t, m, tool)
	settledPane(t, m, sess.ID, "Claude Code v2.1.335")
	pollSession(t, m, sess.ID, status.Idle)
	return sess
}

// pollMessage drives the poll loop until a message reads want, and returns
// every state its sender could have read on the way. A pass that leaves a
// message unsent ends on the notice the status bar shows, and any other
// failure fails the test.
func pollMessage(t *testing.T, m *harness, sessionID, senderID string, id int64, want string) []string {
	t.Helper()
	var seen []string
	if !testenv.WaitFor(60*time.Second, func() bool {
		state := messageStatus(t, m, senderID, id).State
		if len(seen) == 0 || seen[len(seen)-1] != state {
			seen = append(seen, state)
		}
		if state == want {
			return true
		}
		m.poller.SetInput(false, "")
		if err := m.poller.Step().Err; err != nil && !strings.Contains(err.Error(), "without reporting a turn") && !strings.Contains(err.Error(), "unsent in its prompt") {
			t.Fatalf("poll: %v", err)
		}
		return false
	}) {
		t.Fatalf("message %d never read %s, states seen %v\n%s", id, want, seen, inboxStall(t, m, sessionID))
	}
	return seen
}

// pollSession drives the poll loop until the stored status, the one the
// list shows, reads want.
func pollSession(t *testing.T, m *harness, id, want string) {
	t.Helper()
	var got store.Session
	if !testenv.WaitFor(30*time.Second, func() bool {
		m.applyCmd(t, m.refreshCmd())
		var err error
		got, err = m.store.Get(id)
		testenv.Must(t, err)
		return got.Status == want
	}) {
		t.Fatalf("session reads %s, want %s", got.Status, want)
	}
}

// assertSessionAtRest polls until the stored status is one a message may
// land on.
func assertSessionAtRest(t *testing.T, m *harness, id string) {
	t.Helper()
	var got store.Session
	if !testenv.WaitFor(30*time.Second, func() bool {
		m.applyCmd(t, m.refreshCmd())
		var err error
		got, err = m.store.Get(id)
		testenv.Must(t, err)
		return inboxDeliverable(got.Status)
	}) {
		t.Fatalf("session stayed %s after a blocked prompt", got.Status)
	}
}
