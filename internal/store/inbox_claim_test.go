package store

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func openTwoManagerStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "state.db"))
	testenv.Must(t, err)
	t.Cleanup(func() { st.Close() })
	return st
}

func backdateHeartbeat(t *testing.T, st *Store, at time.Time) {
	t.Helper()
	if _, err := st.db.Exec(`UPDATE settings SET value = ? WHERE key = ?`,
		fmt.Sprintf("%d", encodeTime(at)), PollerHeartbeatKey); err != nil {
		t.Fatal(err)
	}
}

func TestClaimPollerStealsOnlyStaleStamps(t *testing.T) {
	st := openTwoManagerStore(t)
	socketA := "/tmp/manager-a/tmux-501/agentmgr"
	socketB := "/tmp/manager-b/tmux-501/agentmgr"
	now := time.Now()

	holder, err := st.ClaimPoller(socketA, now)
	testenv.Must(t, err)
	if holder != socketA {
		t.Fatalf("first claim = %q, want %q", holder, socketA)
	}

	holder, err = st.ClaimPoller(socketB, now.Add(2*time.Second))
	testenv.Must(t, err)
	if holder != socketA {
		t.Fatalf("fresh-stamp claim = %q, want the holder %q to keep it", holder, socketA)
	}

	backdateHeartbeat(t, st, now.Add(-40*time.Second))
	holder, err = st.ClaimPoller(socketB, now.Add(40*time.Second))
	testenv.Must(t, err)
	if holder != socketB {
		t.Fatalf("stale-stamp claim = %q, want %q to take over", holder, socketB)
	}
	holder, err = st.ClaimPoller(socketA, now.Add(41*time.Second))
	testenv.Must(t, err)
	if holder != socketB {
		t.Fatalf("claim behind a fresh competitor = %q, want %q to stay leading", holder, socketB)
	}

	backdateHeartbeat(t, st, now.Add(35*time.Second))
	holder, err = st.ClaimPoller(socketA, now.Add(80*time.Second))
	testenv.Must(t, err)
	if holder != socketA {
		t.Fatalf("reclaim after B's stamp aged = %q, want %q back", holder, socketA)
	}
}

func TestStaleInflightClaimIsRetiredNotRedelivered(t *testing.T) {
	st := openTwoManagerStore(t)
	now := time.Now()
	id, err := st.Enqueue(InboxMessage{
		SessionID: "beefcafe", SenderID: "cafebeef", SenderName: "probe2",
		Body: "matrix ping", Fingerprint: "fp-1", SentAt: now,
	}, DefaultInboxLimits)
	testenv.Must(t, err)
	claimed, err := st.ClaimMessage(id, now)
	if err != nil || !claimed {
		t.Fatalf("first claim = %v, %v", claimed, err)
	}
	if _, err := st.db.Exec(`UPDATE session_inbox SET claimed_at = ? WHERE id = ?`,
		encodeTime(now.Add(-31*time.Second)), id); err != nil {
		t.Fatal(err)
	}
	dropAt := now.Add(31 * time.Second)
	testenv.Must(t, st.MarkDropped(id, dropAt))

	msg, err := st.Message(id, "cafebeef")
	testenv.Must(t, err)
	if !msg.DeliveredAt.Equal(dropAt) {
		t.Fatalf("retired message delivered_at = %v, want %v", msg.DeliveredAt, dropAt)
	}
	if msg.DroppedAt.IsZero() {
		t.Fatal("retired message carries no drop mark, so the sender reads it as delivered")
	}
	if again, err := st.ClaimMessage(id, now.Add(32*time.Second)); err != nil || again {
		t.Fatalf("claim after drop = %v, %v; want refused", again, err)
	}
	before := msg
	testenv.Must(t, st.MarkDelivered(id, now.Add(33*time.Second)))
	msg, err = st.Message(id, "cafebeef")
	testenv.Must(t, err)
	if msg.DeliveredAt != before.DeliveredAt || msg.DroppedAt != before.DroppedAt {
		t.Fatalf("late delivery rewrote the retired row: %+v then %+v", before, msg)
	}
}

func TestReleaseUnsentClaimLeavesALaterClaimAlone(t *testing.T) {
	st := openTwoManagerStore(t)
	first := time.Now()
	id, err := st.Enqueue(message("next task", first), DefaultInboxLimits)
	testenv.Must(t, err)
	claim := func(at time.Time, want bool) {
		t.Helper()
		if got, err := st.ClaimMessage(id, at); err != nil || got != want {
			t.Fatalf("claim = %v, %v, want %v", got, err, want)
		}
	}
	claim(first, true)
	testenv.Must(t, st.ReleaseUnsentClaim(id, first))
	claim(first.Add(time.Second), true)
	testenv.Must(t, st.ReleaseUnsentClaim(id, first))
	if retired, err := st.RetireAbandonedClaim(id, first, time.Now()); err != nil || retired {
		t.Fatalf("expired the wrong claim: %v, %v", retired, err)
	}
	claim(first.Add(2*time.Second), false)
}

func TestClaimMessageIsSingleWinnerUnderConcurrentClaims(t *testing.T) {
	st := openTwoManagerStore(t)
	var seq int
	var name, path string
	testenv.Must(t, st.db.QueryRow("PRAGMA database_list").Scan(&seq, &name, &path))
	other, err := Open(path)
	testenv.Must(t, err)
	t.Cleanup(func() { other.Close() })
	claimers := []*Store{st, other}
	now := time.Now()
	id, err := st.Enqueue(InboxMessage{
		SessionID: "beefcafe", SenderID: "cafebeef", SenderName: "probe2",
		Body: "matrix ping", Fingerprint: "fp-2", SentAt: now,
	}, DefaultInboxLimits)
	testenv.Must(t, err)
	const workers = 8
	wins := make([]bool, workers)
	errors := make([]error, workers)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			claimed, err := claimers[i%len(claimers)].ClaimMessage(id, now)
			mu.Lock()
			wins[i] = claimed
			errors[i] = err
			mu.Unlock()
		}(i)
	}
	wg.Wait()
	total := 0
	for i, w := range wins {
		if errors[i] != nil {
			t.Fatal(errors[i])
		}
		if w {
			total++
		}
	}
	if total != 1 {
		t.Fatalf("concurrent claims = %d winners, want exactly one", total)
	}
}

func TestManagerAwakeAgesWithTheNewestStamp(t *testing.T) {
	st := openTwoManagerStore(t)
	now := time.Now()
	if _, err := st.ClaimPoller("/tmp/a/agentmgr", now); err != nil {
		t.Fatal(err)
	}
	awake, err := st.ManagerAwake(now.Add(1 * time.Second))
	if err != nil || !awake {
		t.Fatalf("fresh stamp awake = %v, %v", awake, err)
	}
	backdateHeartbeat(t, st, now.Add(-31*time.Second))
	awake, err = st.ManagerAwake(now.Add(31 * time.Second))
	if err != nil || awake {
		t.Fatalf("aged stamp awake = %v, %v; want the manager reading as closed", awake, err)
	}
	if _, err := st.ClaimPoller("/tmp/b/agentmgr", now.Add(40*time.Second)); err != nil {
		t.Fatal(err)
	}
	awake, err = st.ManagerAwake(now.Add(41 * time.Second))
	if err != nil || !awake {
		t.Fatalf("competitor stamp awake = %v, %v; want the profile to stay awake", awake, err)
	}
}

func TestInboxWaitsForReviveAfterAnEnd(t *testing.T) {
	st := newTestStore(t)
	row := sample("target01", "")
	testenv.Must(t, st.CreateSession(row))
	now := time.Now()
	id, err := st.Enqueue(message("next task", now), DefaultInboxLimits)
	testenv.Must(t, err)
	testenv.Must(t, st.RequestAfterTurn(row.ID, AfterTurnKill, now))
	ending, err := st.Get(row.ID)
	testenv.Must(t, err)
	testenv.Must(t, st.UpdateStatus(row.ID, status.Dead))
	_, err = st.CompleteAfterTurn(ending)
	testenv.Must(t, err)
	if claimed, err := st.ClaimMessage(id, now); err != nil || claimed {
		t.Fatalf("a stale poll claimed mail for a dead session: %v, %v", claimed, err)
	}
	testenv.Must(t, st.SetAgentLaunchedAt(row.ID, now.Add(time.Second)))
	testenv.Must(t, st.UpdateStatus(row.ID, status.Idle))
	if claimed, err := st.ClaimMessage(id, now); err != nil || !claimed {
		t.Fatalf("claim after revive = %v, %v", claimed, err)
	}
}
