package execution

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/sessioncmd"
	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/testenv"
	"github.com/YoanWai/agent-manager/internal/tmux"
	"github.com/charmbracelet/x/ansi"
)

// The draft every captured frame holds.
const capturedDraft = "fix the login bug"

// A draft someone typed and left with the caret at its start has no text
// before the caret. The queue waits behind it, in every tool whose empty
// composer was captured, and goes on once the draft is cleared.
func TestInboxHoldsTheQueueBehindADraftWithTheCaretAtItsStart(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	for _, frames := range composerFrames(t) {
		t.Run(frames.tool, func(t *testing.T) {
			m := buildModel(t)
			sess := spawnedSession(t, m, frames.replay("composer-draft-start"))
			sender := senderSession(t, m)
			id := sendFrom(t, m, sender, sess.ID, "then open the pull request")
			pane := settledPane(t, m, sess.ID, capturedDraft)
			if delivered, err := m.poller.maybeDeliverInbox(sess, pane, status.Idle, true); delivered || err != nil {
				t.Fatalf("a pass over a draft with the caret at its start delivered %v, %v", delivered, err)
			}
			if state := messageStatus(t, m, sender, id); state.State != "queued" {
				t.Fatalf("a message behind a draft reads %q", sessioncmd.FormatMessageState(state))
			}
			if after := settledPane(t, m, sess.ID, capturedDraft); after != pane {
				t.Fatalf("the draft changed under a held message:\n%s", ansi.Strip(after))
			}

			testenv.Must(t, m.tmux.SendKeys(sess.ID, "C-u"))
			pane = paneWithout(t, m, sess.ID, capturedDraft)
			if _, err := m.poller.maybeDeliverInbox(sess, pane, status.Idle, true); err != nil {
				t.Fatalf("maybeDeliverInbox: %v", err)
			}
			if state := messageStatus(t, m, sender, id); state.State != "delivered" {
				t.Fatalf("a message was not delivered once the draft was cleared: %q", sessioncmd.FormatMessageState(state))
			}
		})
	}
}

// The hint a tool draws after the caret of its empty composer is not a
// draft, so it holds nothing back.
func TestInboxDeliversIntoAnEmptyComposerShowingItsHint(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	for _, frames := range composerFrames(t) {
		t.Run(frames.tool, func(t *testing.T) {
			m := buildModel(t)
			sess := spawnedSession(t, m, frames.replay("composer-empty"))
			sender := senderSession(t, m)
			pane := settledPane(t, m, sess.ID, frames.lastLine(t, "composer-empty"))
			id := sendFrom(t, m, sender, sess.ID, "then open the pull request")
			if _, err := m.poller.maybeDeliverInbox(sess, pane, status.Idle, true); err != nil {
				t.Fatalf("maybeDeliverInbox: %v", err)
			}
			if state := messageStatus(t, m, sender, id); state.State != "delivered" {
				t.Fatalf("a message to an empty composer reads %q", sessioncmd.FormatMessageState(state))
			}
		})
	}
}

// Under NO_COLOR Claude Code draws its opening example without the faint
// pen that tells a hint from a draft, so its wording is what the gate reads
// there: the example holds nothing back, and a draft with the caret at its
// start still holds the queue.
func TestInboxReadsAComposerDrawnWithoutColor(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	t.Run("opening example", func(t *testing.T) {
		m := buildModel(t)
		sess := spawnedSession(t, m, claudeNoColor.replay("composer-empty-no-color"))
		sender := senderSession(t, m)
		pane := settledPane(t, m, sess.ID, "Try ")
		if strings.Contains(pane, "\x1b[") {
			t.Fatalf("fixture no longer reproduces NO_COLOR: the pane carries a pen:\n%q", pane)
		}
		id := sendFrom(t, m, sender, sess.ID, "then open the pull request")
		if _, err := m.poller.maybeDeliverInbox(sess, pane, status.Idle, true); err != nil {
			t.Fatalf("maybeDeliverInbox: %v", err)
		}
		if state := messageStatus(t, m, sender, id); state.State != "delivered" {
			t.Fatalf("a message to an empty composer drawn without color reads %q", sessioncmd.FormatMessageState(state))
		}
	})
	t.Run("draft with the caret at its start", func(t *testing.T) {
		m := buildModel(t)
		sess := spawnedSession(t, m, claudeNoColor.replay("composer-draft-start-no-color"))
		sender := senderSession(t, m)
		pane := settledPane(t, m, sess.ID, capturedDraft)
		id := sendFrom(t, m, sender, sess.ID, "then open the pull request")
		if delivered, err := m.poller.maybeDeliverInbox(sess, pane, status.Idle, true); delivered || err != nil {
			t.Fatalf("a pass over a draft drawn without color delivered %v, %v", delivered, err)
		}
		if state := messageStatus(t, m, sender, id); state.State != "queued" {
			t.Fatalf("a message behind a draft drawn without color reads %q", sessioncmd.FormatMessageState(state))
		}
	})
}

// A paste a send left unsent is still in the composer after the manager
// restarts, which forgets every send before it. The next message waits
// behind it there too, with the caret at its start.
func TestInboxHoldsTheQueueBehindAPasteLeftUnsentBeforeARestart(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	m := buildModel(t)
	sess := spawnedSession(t, m, "claude-stranded")
	sender := senderSession(t, m)
	sendFrom(t, m, sender, sess.ID, "rebase on main\nthen run the suite")
	pane := settledPane(t, m, sess.ID, "Try ")
	if _, err := m.poller.maybeDeliverInbox(sess, pane, status.Idle, true); !errors.Is(err, tmux.ErrUnsubmitted) {
		t.Fatalf("a paste no Enter submitted reported %v", err)
	}

	restartManager(t, m)
	next := sendFrom(t, m, sender, sess.ID, "then open the pull request")
	pane = settledPane(t, m, sess.ID, "[Pasted text")
	if delivered, err := m.poller.maybeDeliverInbox(sess, pane, status.Idle, true); delivered || err != nil {
		t.Fatalf("a pass after a restart over an unsent paste delivered %v, %v", delivered, err)
	}
	if state := messageStatus(t, m, sender, next); state.State != "queued" {
		t.Fatalf("a message behind a paste left before a restart reads %q", sessioncmd.FormatMessageState(state))
	}
}

// restartManager replaces the harness's runner with a new one over the same
// store and tmux server, the way a manager that restarted finds them.
func restartManager(t *testing.T, m *harness) {
	t.Helper()
	engine, err := status.NewEngine(m.cfg)
	testenv.Must(t, err)
	m.poller.captureWait.Wait()
	m.poller = New(Dependencies{Store: m.store, TMux: m.tmux, Engine: engine, Hooks: m.hooks, Git: m.gitDrv}, OptionsFromConfig(m.cfg))
}

// paneWithout waits for text to leave the pane, then for the pane to
// settle.
func paneWithout(t *testing.T, m *harness, sessionID, text string) string {
	t.Helper()
	var pane string
	if !testenv.WaitFor(60*time.Second, func() bool {
		var err error
		pane, err = m.tmux.CapturePane(sessionID)
		testenv.Must(t, err)
		return !strings.Contains(ansi.Strip(pane), text)
	}) {
		t.Fatalf("pane still shows %q:\n%s", text, ansi.Strip(pane))
	}
	return settledPane(t, m, sessionID)
}
