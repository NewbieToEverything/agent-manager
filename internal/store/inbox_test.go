package store

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func message(body string, at time.Time) InboxMessage {
	return InboxMessage{
		SessionID:   "target01",
		SenderID:    "sender01",
		SenderName:  "payments-fix",
		Body:        body,
		Fingerprint: body,
		SentAt:      at,
	}
}

func TestEnqueueDeliverAndAck(t *testing.T) {
	st := newTestStore(t)
	now := time.Now()

	id, err := st.Enqueue(message("rebase on main", now), DefaultInboxLimits)
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	if id == 0 {
		t.Fatal("Enqueue returned no id")
	}
	queued, err := st.QueuedCount("target01")
	if err != nil || queued != 1 {
		t.Fatalf("queued = %d, err %v", queued, err)
	}

	head, ok, err := st.HeadMessage("target01")
	if err != nil || !ok {
		t.Fatalf("HeadMessage: %v, ok=%v", err, ok)
	}
	if head.ID != id || head.Body != "rebase on main" || head.SenderName != "payments-fix" {
		t.Fatalf("head = %+v", head)
	}
	if !head.ClaimedAt.IsZero() {
		t.Fatalf("a fresh message must not read as claimed: %+v", head)
	}

	claimed, err := st.ClaimMessage(id, now)
	if err != nil || !claimed {
		t.Fatalf("ClaimMessage: %v, claimed=%v", err, claimed)
	}
	// A second claim is what a racing manager would attempt; only one may win.
	again, err := st.ClaimMessage(id, now)
	if err != nil || again {
		t.Fatalf("second claim = %v, err %v", again, err)
	}
	if err := st.MarkDelivered(id, now); err != nil {
		t.Fatalf("MarkDelivered: %v", err)
	}
	if _, ok, err := st.HeadMessage("target01"); err != nil || ok {
		t.Fatalf("a delivered message is still queued: ok=%v err=%v", ok, err)
	}

	state, err := st.Message(id, "sender01")
	if err != nil {
		t.Fatalf("Message: %v", err)
	}
	if state.DeliveredAt.IsZero() || !state.ReadAt.IsZero() {
		t.Fatalf("state = %+v", state)
	}
	if err := st.MarkRead("target01", "sender01", now); err != nil {
		t.Fatalf("MarkRead: %v", err)
	}
	state, err = st.Message(id, "sender01")
	if err != nil || state.ReadAt.IsZero() {
		t.Fatalf("ack did not land: %+v err %v", state, err)
	}
}

func TestEnqueueGuardsAgainstLoops(t *testing.T) {
	st := newTestStore(t)
	now := time.Now()
	limits := InboxLimits{QueueCap: 3, RateCap: 2, RateWindow: time.Minute, DedupeWindow: time.Minute}

	if _, err := st.Enqueue(message("first", now), limits); err != nil {
		t.Fatalf("first: %v", err)
	}
	if _, err := st.Enqueue(message("first", now), limits); !errors.Is(err, ErrInboxDuplicate) {
		t.Fatalf("repeat of an identical message = %v, want ErrInboxDuplicate", err)
	}
	if _, err := st.Enqueue(message("second", now), limits); err != nil {
		t.Fatalf("second: %v", err)
	}
	if _, err := st.Enqueue(message("third", now), limits); !errors.Is(err, ErrInboxRateLimited) {
		t.Fatalf("third within the window = %v, want ErrInboxRateLimited", err)
	}
	// Past the rate window the sender is allowed again, up to the queue cap.
	later := now.Add(2 * time.Minute)
	if _, err := st.Enqueue(message("third", later), limits); err != nil {
		t.Fatalf("after the window: %v", err)
	}
	if _, err := st.Enqueue(message("fourth", later), limits); !errors.Is(err, ErrInboxFull) {
		t.Fatalf("past the queue cap = %v, want ErrInboxFull", err)
	}
}

func pairMessage(from, to, body string, at time.Time) InboxMessage {
	return InboxMessage{
		SessionID:   to,
		SenderID:    from,
		SenderName:  from,
		Body:        body,
		Fingerprint: body,
		SentAt:      at,
	}
}

func TestEnqueueLetsAPairKeepTalkingUnderTheSenderLimits(t *testing.T) {
	st := newTestStore(t)
	start := time.Now()
	var last InboxMessage
	for turn := range 40 {
		from, to := "sessA", "sessB"
		if turn%2 == 1 {
			from, to = to, from
		}
		last = pairMessage(from, to, fmt.Sprintf("%s->%s turn %d", from, to, turn), start.Add(time.Duration(turn)*15*time.Second))
		id, err := st.Enqueue(last, DefaultInboxLimits)
		if err != nil {
			t.Fatalf("turn %d %s->%s within ten minutes: %v", turn, from, to, err)
		}
		if err := st.MarkDelivered(id, last.SentAt); err != nil {
			t.Fatalf("MarkDelivered turn %d: %v", turn, err)
		}
	}

	if _, err := st.Enqueue(last, DefaultInboxLimits); !errors.Is(err, ErrInboxDuplicate) {
		t.Fatalf("a repeat of the last turn = %v, want ErrInboxDuplicate", err)
	}
	burst := last.SentAt.Add(time.Second)
	var err error
	for n := 0; n <= DefaultInboxLimits.RateCap && err == nil; n++ {
		_, err = st.Enqueue(pairMessage(last.SenderID, last.SessionID, fmt.Sprintf("burst %d", n), burst), DefaultInboxLimits)
	}
	if !errors.Is(err, ErrInboxRateLimited) {
		t.Fatalf("a burst past the sender limit = %v, want ErrInboxRateLimited", err)
	}
}

func TestInboxIsScopedPerRecipientAndSweptWhenDelivered(t *testing.T) {
	st := newTestStore(t)
	now := time.Now()
	limits := DefaultInboxLimits

	first, err := st.Enqueue(message("for target", now), limits)
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	other := message("for the other one", now)
	other.SessionID = "target02"
	if _, err := st.Enqueue(other, limits); err != nil {
		t.Fatalf("Enqueue other: %v", err)
	}
	counts, err := st.QueuedCounts()
	if err != nil {
		t.Fatalf("QueuedCounts: %v", err)
	}
	if counts["target01"] != 1 || counts["target02"] != 1 {
		t.Fatalf("counts = %v", counts)
	}

	if err := st.MarkDelivered(first, now); err != nil {
		t.Fatalf("MarkDelivered: %v", err)
	}
	if err := st.PruneInbox(now.Add(time.Hour)); err != nil {
		t.Fatalf("PruneInbox: %v", err)
	}
	counts, err = st.QueuedCounts()
	if err != nil {
		t.Fatalf("QueuedCounts after prune: %v", err)
	}
	if _, swept := counts["target01"]; swept {
		t.Fatalf("delivered message survived the prune: %v", counts)
	}
	// An undelivered message is the queue itself and must never be swept.
	if counts["target02"] != 1 {
		t.Fatalf("prune took a queued message: %v", counts)
	}
}

// The retention window is the sender's window to read a receipt, and it
// runs from delivery: an undelivered message is never swept, so one can
// wait days behind an agent parked on a dialog and still be brand new to
// its sender when it finally lands.
func TestPruneMeasuresRetentionFromDeliveryRatherThanFromSending(t *testing.T) {
	st := newTestStore(t)
	now := time.Now()
	id, err := st.Enqueue(message("rebase on main", now.Add(-30*time.Hour)), DefaultInboxLimits)
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	if err := st.MarkDelivered(id, now); err != nil {
		t.Fatalf("MarkDelivered: %v", err)
	}
	if err := st.PruneInbox(now.Add(-24 * time.Hour)); err != nil {
		t.Fatalf("PruneInbox: %v", err)
	}
	if _, err := st.Message(id, "sender01"); err != nil {
		t.Fatalf("a message delivered a moment ago was swept: %v", err)
	}
	// Its own window passing is what retires it.
	if err := st.PruneInbox(now.Add(time.Hour)); err != nil {
		t.Fatalf("PruneInbox: %v", err)
	}
	if _, err := st.Message(id, "sender01"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("a message past its own window survived: %v", err)
	}
}

func TestDeletingASessionTakesItsMessagesBothWays(t *testing.T) {
	st := newTestStore(t)
	now := time.Now()
	for _, sess := range []Session{
		{ID: "target01", Name: "target", Tool: "claude", Cwd: "/tmp", Status: "idle"},
		{ID: "sender01", Name: "sender", Tool: "claude", Cwd: "/tmp", Status: "idle"},
	} {
		if err := st.CreateSession(sess); err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
	}
	if _, err := st.Enqueue(message("inbound", now), DefaultInboxLimits); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	// Either end must clear the message: ids come from a fresh UUID prefix,
	// so a survivor could re-attach to a later session.
	if err := st.Delete("target01"); err != nil {
		t.Fatalf("Delete the recipient: %v", err)
	}
	counts, err := st.QueuedCounts()
	if err != nil {
		t.Fatalf("QueuedCounts: %v", err)
	}
	if len(counts) != 0 {
		t.Fatalf("messages survived their recipient: %v", counts)
	}
	if _, err := st.Enqueue(message("inbound again", now), DefaultInboxLimits); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	if err := st.Delete("sender01"); err != nil {
		t.Fatalf("Delete the sender: %v", err)
	}
	counts, err = st.QueuedCounts()
	if err != nil {
		t.Fatalf("QueuedCounts: %v", err)
	}
	if len(counts) != 0 {
		t.Fatalf("messages survived their sender: %v", counts)
	}
}

// MarkDropped retires a message the poller could not prove reached the
// pane: it leaves the queue for good, and a later ack from its recipient
// must not dress it up as read.
func TestMarkDroppedRetiresTheMessageForGood(t *testing.T) {
	st := newTestStore(t)
	now := time.Now()

	id, err := st.Enqueue(message("rebase on main", now), DefaultInboxLimits)
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	if err := st.MarkDropped(id, now); err != nil {
		t.Fatalf("MarkDropped: %v", err)
	}
	if _, ok, err := st.HeadMessage("target01"); err != nil || ok {
		t.Fatalf("a dropped message is still queued: ok=%v err=%v", ok, err)
	}
	state, err := st.Message(id, "sender01")
	if err != nil {
		t.Fatalf("Message: %v", err)
	}
	if state.DroppedAt.IsZero() || state.DeliveredAt.IsZero() {
		t.Fatalf("dropping did not retire the row: %+v", state)
	}
	if err := st.MarkRead("target01", "sender01", now); err != nil {
		t.Fatalf("MarkRead: %v", err)
	}
	state, err = st.Message(id, "sender01")
	if err != nil || !state.ReadAt.IsZero() {
		t.Fatalf("an ack reached a dropped message: %+v err %v", state, err)
	}
}

// MarkUnsubmitted retires a message as a drop does, which is how a manager
// from before the state reads it, and stamps what tells the two apart.
func TestMarkUnsubmittedRetiresTheMessageAsADropWithItsOwnStamp(t *testing.T) {
	st := newTestStore(t)
	now := time.Now()

	id, err := st.Enqueue(message("rebase on main", now), DefaultInboxLimits)
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	if err := st.MarkUnsubmitted(id, now); err != nil {
		t.Fatalf("MarkUnsubmitted: %v", err)
	}
	if _, ok, err := st.HeadMessage("target01"); err != nil || ok {
		t.Fatalf("an unsubmitted message is still queued: ok=%v err=%v", ok, err)
	}
	state, err := st.Message(id, "sender01")
	if err != nil {
		t.Fatalf("Message: %v", err)
	}
	if state.UnsubmittedAt.IsZero() || state.DroppedAt.IsZero() || state.DeliveredAt.IsZero() {
		t.Fatalf("an unsubmitted message was not retired as a drop: %+v", state)
	}
	if err := st.MarkDelivered(id, now.Add(time.Minute)); err != nil {
		t.Fatalf("MarkDelivered: %v", err)
	}
	if again, err := st.Message(id, "sender01"); err != nil || !again.DeliveredAt.Equal(state.DeliveredAt) {
		t.Fatalf("a retired message was recorded again: %+v err %v", again, err)
	}
}

// A message sent with Enter to a recipient that may still turn it away is
// stamped delivered at the time it was sent, which is all a manager from
// before the state reads, and counts as waiting until it settles. Only a
// claimed message still undelivered can be marked.
func TestMarkSubmittedStampsTheDeliveryAndWaitsToBeSettled(t *testing.T) {
	st := newTestStore(t)
	now := time.Now()

	id, err := st.Enqueue(message("rebase on main", now), DefaultInboxLimits)
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	if err := st.MarkSubmitted(id, now); err != nil {
		t.Fatalf("MarkSubmitted: %v", err)
	}
	if head, _, err := st.HeadMessage("target01"); err != nil || !head.SubmittedAt.IsZero() {
		t.Fatalf("an unclaimed message was marked submitted: %+v err %v", head, err)
	}
	if claimed, err := st.ClaimMessage(id, now); err != nil || !claimed {
		t.Fatalf("ClaimMessage: %v, %v", claimed, err)
	}
	sent := now.Add(time.Second)
	if err := st.MarkSubmitted(id, sent); err != nil {
		t.Fatalf("MarkSubmitted: %v", err)
	}
	next, err := st.Enqueue(message("then run the suite", now), DefaultInboxLimits)
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	head, queued, err := st.HeadMessage("target01")
	if err != nil || !queued || head.ID != id || !head.SubmittedAt.Equal(sent) {
		t.Fatalf("a submitted message left the head of its queue: %+v queued=%v err %v", head, queued, err)
	}
	if err := st.MarkDelivered(next, now); err != nil {
		t.Fatalf("MarkDelivered: %v", err)
	}
	if count, err := st.QueuedCount("target01"); err != nil || count != 1 {
		t.Fatalf("a submitted message counts %d waiting, err %v", count, err)
	}
	if counts, err := st.QueuedCounts(); err != nil || counts["target01"] != 1 {
		t.Fatalf("a submitted message counts %v waiting, err %v", counts, err)
	}
	state, err := st.Message(id, "sender01")
	if err != nil {
		t.Fatalf("Message: %v", err)
	}
	if !state.SubmittedAt.Equal(sent) || !state.DeliveredAt.Equal(sent) || !state.DroppedAt.IsZero() {
		t.Fatalf("a submitted message reads %+v", state)
	}
	if err := st.MarkSubmitted(id, sent.Add(time.Minute)); err != nil {
		t.Fatalf("MarkSubmitted: %v", err)
	}
	if again, err := st.Message(id, "sender01"); err != nil || !again.SubmittedAt.Equal(sent) {
		t.Fatalf("a submitted message was marked again: %+v err %v", again, err)
	}
}

// A turn settles a submitted message as the delivery it is already stamped
// as, and nothing settles it a second time.
func TestConfirmSubmittedLeavesTheMessageDelivered(t *testing.T) {
	st := newTestStore(t)
	id, sent := submittedMessage(t, st)

	if err := st.ConfirmSubmitted(id); err != nil {
		t.Fatalf("ConfirmSubmitted: %v", err)
	}
	if err := st.RetireSubmitted(id, sent.Add(time.Minute)); err != nil {
		t.Fatalf("RetireSubmitted: %v", err)
	}
	state, err := st.Message(id, "sender01")
	if err != nil {
		t.Fatalf("Message: %v", err)
	}
	if !state.SubmittedAt.IsZero() || !state.DeliveredAt.Equal(sent) || !state.DroppedAt.IsZero() || !state.UnsubmittedAt.IsZero() {
		t.Fatalf("a confirmed message reads %+v", state)
	}
	if _, waiting, err := st.HeadMessage("target01"); err != nil || waiting {
		t.Fatalf("a confirmed message still waits: %v, %v", waiting, err)
	}
	if count, err := st.QueuedCount("target01"); err != nil || count != 0 {
		t.Fatalf("a confirmed message counts %d waiting, err %v", count, err)
	}
}

// A recipient at rest with no turn settles a submitted message as
// unsubmitted, dropped as well for a manager from before either state, and
// a reply does not then read it as answered.
func TestRetireSubmittedLeavesTheMessageUnsubmitted(t *testing.T) {
	st := newTestStore(t)
	id, sent := submittedMessage(t, st)

	retired := sent.Add(time.Minute)
	if err := st.RetireSubmitted(id, retired); err != nil {
		t.Fatalf("RetireSubmitted: %v", err)
	}
	if err := st.ConfirmSubmitted(id); err != nil {
		t.Fatalf("ConfirmSubmitted: %v", err)
	}
	if err := st.MarkRead("target01", "sender01", retired); err != nil {
		t.Fatalf("MarkRead: %v", err)
	}
	state, err := st.Message(id, "sender01")
	if err != nil {
		t.Fatalf("Message: %v", err)
	}
	if !state.SubmittedAt.IsZero() || !state.UnsubmittedAt.Equal(retired) || !state.DroppedAt.Equal(retired) || !state.ReadAt.IsZero() {
		t.Fatalf("a retired message reads %+v", state)
	}
	if _, waiting, err := st.HeadMessage("target01"); err != nil || waiting {
		t.Fatalf("a retired message still waits: %v, %v", waiting, err)
	}
}

func submittedMessage(t *testing.T, st *Store) (int64, time.Time) {
	t.Helper()
	sent := time.Now()
	id, err := st.Enqueue(message("rebase on main", sent), DefaultInboxLimits)
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	if claimed, err := st.ClaimMessage(id, sent); err != nil || !claimed {
		t.Fatalf("ClaimMessage: %v, %v", claimed, err)
	}
	if err := st.MarkSubmitted(id, sent); err != nil {
		t.Fatalf("MarkSubmitted: %v", err)
	}
	return id, sent
}

// Two managers starting against one store must not both come away holding
// it: the loser would speak for the same unclaimed sessions from a tmux
// server that cannot see their panes.
func TestClaimPollerHoldsForOneManagerAtATime(t *testing.T) {
	st := newTestStore(t)
	now := time.Now()
	const first, second = "/tmp/first/agentmgr", "/tmp/second/agentmgr"

	holder, err := st.ClaimPoller(first, now)
	testenv.Must(t, err)
	if holder != first {
		t.Fatalf("holder of an unclaimed store = %q, want %q", holder, first)
	}

	holder, err = st.ClaimPoller(second, now)
	testenv.Must(t, err)
	if holder != first {
		t.Fatalf("holder = %q, want the awake %q to keep it", holder, first)
	}

	holder, err = st.ClaimPoller(second, now.Add(2*PollerHeartbeatStale))
	testenv.Must(t, err)
	if holder != second {
		t.Fatalf("holder = %q, want %q once the first stopped stamping", holder, second)
	}
	stamp, err := st.Setting(PollerHeartbeatKey)
	testenv.Must(t, err)
	if stamp == "" {
		t.Fatal("a claim should stamp the heartbeat its readers wait on")
	}
}

// Two managers starting at the same instant reach the empty store together,
// which is what a read followed by a separate write cannot survive: both
// would read "unclaimed" and both would write themselves in.
func TestClaimPollerSettlesOneHolderUnderARace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "race.db")
	first, err := Open(path)
	testenv.Must(t, err)
	defer first.Close()
	second, err := Open(path)
	testenv.Must(t, err)
	defer second.Close()

	now := time.Now()
	start := make(chan struct{})
	holders := make(chan string, 2)
	errs := make(chan error, 2)
	for _, claim := range []struct {
		store  *Store
		socket string
	}{{first, "/tmp/first/agentmgr"}, {second, "/tmp/second/agentmgr"}} {
		go func() {
			<-start
			holder, err := claim.store.ClaimPoller(claim.socket, now)
			holders <- holder
			errs <- err
		}()
	}
	close(start)

	seen := make([]string, 0, 2)
	for range 2 {
		testenv.Must(t, <-errs)
		seen = append(seen, <-holders)
	}
	if seen[0] != seen[1] {
		t.Fatalf("the two managers came away with different holders: %q and %q", seen[0], seen[1])
	}
	stored, err := first.Setting(PollerSocketKey)
	testenv.Must(t, err)
	if stored != seen[0] {
		t.Fatalf("stored holder = %q, want the one both managers read, %q", stored, seen[0])
	}
}
