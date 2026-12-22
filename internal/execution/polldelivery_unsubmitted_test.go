package execution

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/sessioncmd"
	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/store"
	"github.com/YoanWai/agent-manager/internal/testenv"
	"github.com/YoanWai/agent-manager/internal/tmux"
	"github.com/charmbracelet/x/ansi"
	"github.com/google/uuid"
)

// One cursor key moves Claude Code's caret from the end of a collapsed
// paste to its start, where no text sits before the caret. The submit check
// still reads that composer as holding the paste, with a status line and
// the mode footer under it or without them, and presses Enter again.
func TestInboxPressesEnterAgainOnAPasteWithTheCaretAtItsStart(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	for _, tool := range []string{"claude-statusline", "claude-plain"} {
		t.Run(tool, func(t *testing.T) {
			m := buildModel(t)
			sess := spawnedSession(t, m, tool)
			sender := senderSession(t, m)
			// The empty composer shows a hint after its caret, with a status
			// line under it or not. Neither is a draft before the first
			// message, nor the paste still there after it.
			for _, body := range []string{"rebase on main\nthen run the suite", "then open the pull request"} {
				id := sendFrom(t, m, sender, sess.ID, body)
				pane := settledPane(t, m, sess.ID, "Try ")
				if _, err := m.poller.maybeDeliverInbox(sess, pane, status.Idle, true); err != nil {
					t.Fatalf("maybeDeliverInbox: %v", err)
				}
				if state := messageStatus(t, m, sender, id); state.State != "delivered" {
					t.Fatalf("a message the second Enter submitted reads %q", sessioncmd.FormatMessageState(state))
				}
				if after := composerHoldsPaste(t, m, sess.ID); after != "" {
					t.Fatalf("a message recorded as delivered sits in the composer:\n%s", after)
				}
			}
		})
	}
}

// A paste still in the composer after every Enter reached the prompt but
// not the agent. Its sender is told so, and it is never pasted a second
// time.
func TestInboxRecordsAClaudePasteNoEnterSubmittedAsUnsubmitted(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	m := buildModel(t)
	sess := spawnedSession(t, m, "claude-stranded")
	sender := senderSession(t, m)
	id := sendFrom(t, m, sender, sess.ID, "rebase on main\nthen run the suite")
	pane := settledPane(t, m, sess.ID, "Try ")

	_, err := m.poller.maybeDeliverInbox(sess, pane, status.Idle, true)
	if !errors.Is(err, tmux.ErrUnsubmitted) || !strings.Contains(err.Error(), "unsent in its prompt") {
		t.Fatalf("a paste no Enter submitted reported %v", err)
	}
	state := messageStatus(t, m, sender, id)
	if state.State != "unsubmitted" || state.DeliveredAt != "" || !strings.Contains(state.Reason, "still there unsent") {
		t.Fatalf("a paste no Enter submitted reads %q", sessioncmd.FormatMessageState(state))
	}
	if composerHoldsPaste(t, m, sess.ID) == "" {
		t.Fatal("fixture no longer reproduces the hazard: the paste must stay in the composer")
	}
	if delivered, err := m.poller.maybeDeliverInbox(sess, pane, status.Idle, true); delivered || err != nil {
		t.Fatalf("a second pass delivered %v, %v", delivered, err)
	}
	if queued, _ := m.store.QueuedCount(sess.ID); queued != 0 {
		t.Fatal("an unsubmitted paste was left to be typed again")
	}
}

// The unsent paste is left with the caret at its start, which reads as an
// empty composer. A later message pasted there would be submitted together
// with it by one Enter, so the queue waits until the composer changes.
func TestInboxHoldsTheQueueBehindAnUnsubmittedPaste(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	m := buildModel(t)
	sess := spawnedSession(t, m, "claude-stranded")
	sender := senderSession(t, m)
	sendFrom(t, m, sender, sess.ID, "rebase on main\nthen run the suite")
	pane := settledPane(t, m, sess.ID, "Try ")
	if _, err := m.poller.maybeDeliverInbox(sess, pane, status.Idle, true); !errors.Is(err, tmux.ErrUnsubmitted) {
		t.Fatalf("a paste no Enter submitted reported %v", err)
	}

	next := sendFrom(t, m, sender, sess.ID, "then open the pull request")
	pane = settledPane(t, m, sess.ID, "[Pasted text")
	if delivered, err := m.poller.maybeDeliverInbox(sess, pane, status.Idle, true); delivered || err != nil {
		t.Fatalf("a pass over an unsent paste delivered %v, %v", delivered, err)
	}
	if state := messageStatus(t, m, sender, next); state.State != "queued" {
		t.Fatalf("a message behind an unsent paste reads %q", sessioncmd.FormatMessageState(state))
	}

	testenv.Must(t, m.tmux.SendKeys(sess.ID, "C-c"))
	pane = settledPane(t, m, sess.ID, "Try ")
	if _, err := m.poller.maybeDeliverInbox(sess, pane, status.Idle, true); !errors.Is(err, tmux.ErrUnsubmitted) {
		t.Fatalf("a paste into the cleared composer reported %v", err)
	}
	if state := messageStatus(t, m, sender, next); state.State != "unsubmitted" {
		t.Fatalf("a message was not typed once the composer was cleared: %q", sessioncmd.FormatMessageState(state))
	}
}

// A send that runs out of time while its paste sits in the composer did
// reach the prompt. Telling its sender it never did invites a second copy.
func TestInboxRecordsAPasteLeftAtTheDeadlineAsUnsubmitted(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	m := buildModel(t)
	sess := spawnedSession(t, m, "stuck-tool")
	sender := senderSession(t, m)
	id := sendFrom(t, m, sender, sess.ID, "rebase on main\nthen run the suite")
	pane := settledPane(t, m, sess.ID, "❯")

	// Long enough for the paste to land, shorter than the three Enters.
	budget := automaticDeliveryTimeout
	automaticDeliveryTimeout = 2 * time.Second
	t.Cleanup(func() { automaticDeliveryTimeout = budget })

	_, err := m.poller.maybeDeliverInbox(sess, pane, status.Idle, true)
	if err == nil || errors.Is(err, tmux.ErrUnsubmitted) {
		t.Fatalf("fixture no longer reproduces the hazard: the send must run out of time, got %v", err)
	}
	if state := messageStatus(t, m, sender, id); state.State != "unsubmitted" {
		t.Fatalf("a paste left in the composer at the deadline reads %q", sessioncmd.FormatMessageState(state))
	}
}

// A launch input that runs out of time with its paste in the composer is
// held behind like any unsent paste, so the next message is not pasted onto
// it once the caret sits at its start.
func TestInboxHoldsTheQueueBehindALaunchInputLeftAtTheDeadline(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	m := buildModel(t)
	sendMode := m.cfg.Tools["claude-stranded"]
	sendMode.PromptMode = "send"
	m.cfg.Tools["claude-stranded"] = sendMode
	if err := m.spawnSession("claude-stranded", "worker", t.TempDir(), "", "rebase on main\n\nthen run the suite", false, false); err != nil {
		t.Fatalf("spawn: %v", err)
	}
	sess, err := m.store.Get(m.sessionRows()[0].ID)
	testenv.Must(t, err)
	pane := settledPane(t, m, sess.ID, "Try ")

	// Long enough for the paste to land, shorter than the three Enters.
	budget := automaticDeliveryTimeout
	automaticDeliveryTimeout = 2 * time.Second
	t.Cleanup(func() { automaticDeliveryTimeout = budget })
	if _, err := m.poller.maybeSendPendingInput(sess, pane, true); err == nil || errors.Is(err, tmux.ErrUnsubmitted) {
		t.Fatalf("fixture no longer reproduces the hazard: the send must run out of time, got %v", err)
	}
	automaticDeliveryTimeout = budget

	sender := senderSession(t, m)
	next := sendFrom(t, m, sender, sess.ID, "then open the pull request")
	pane = settledPane(t, m, sess.ID, "[Pasted text")
	if delivered, err := m.poller.maybeDeliverInbox(sess, pane, status.Idle, true); delivered || err != nil {
		t.Fatalf("a pass over an unsent launch input delivered %v, %v", delivered, err)
	}
	if state := messageStatus(t, m, sender, next); state.State != "queued" {
		t.Fatalf("a message behind an unsent launch input reads %q", sessioncmd.FormatMessageState(state))
	}
}

// senderSession is a session of its own, the sender message-status answers
// to.
func senderSession(t *testing.T, m *harness) string {
	t.Helper()
	sender := store.Session{ID: uuid.NewString()[:8], Name: "payments-fix", Tool: "claude", Cwd: t.TempDir(), Status: status.Idle, CreatedAt: time.Now()}
	testenv.Must(t, m.store.CreateSession(sender))
	return sender.ID
}

func sendFrom(t *testing.T, m *harness, senderID, targetID, body string) int64 {
	t.Helper()
	id, err := m.store.Enqueue(store.InboxMessage{
		SessionID:   targetID,
		SenderID:    senderID,
		SenderName:  "payments-fix",
		Body:        body,
		Fingerprint: body,
		SentAt:      time.Now(),
	}, store.DefaultInboxLimits)
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	return id
}

// messageStatus is what `agent-manager message-status` reports to a
// message's sender.
func messageStatus(t *testing.T, m *harness, senderID string, id int64) sessioncmd.MessageState {
	t.Helper()
	backend, err := sessioncmd.BorrowBackend(sessioncmd.Runtime{Config: m.cfg, Store: m.store, Driver: m.tmux, Hooks: m.hooks, Snapshot: m.store.SetSnapshot})
	testenv.Must(t, err)
	state, err := sessioncmd.NewSessionsWithBackend(backend, sessioncmd.CLIVocabulary()).MessageStatus(senderID, id)
	testenv.Must(t, err)
	return state
}

// composerHoldsPaste returns the pane while a collapsed paste is on it.
func composerHoldsPaste(t *testing.T, m *harness, sessionID string) string {
	t.Helper()
	pane, err := m.tmux.CapturePane(sessionID)
	testenv.Must(t, err)
	if clean := ansi.Strip(pane); strings.Contains(clean, "[Pasted text") {
		return clean
	}
	return ""
}
