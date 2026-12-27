package store

import (
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestFlagTakesIdleOnlyAndClears(t *testing.T) {
	st := newTestStore(t)
	for _, from := range []string{"finished", "working", "dead"} {
		st.CreateSession(sample(from, "g1"))
		testenv.Must(t, st.UpdateStatus(from, from))
		testenv.Must(t, st.Flag(from))
		if got, err := st.Get(from); err != nil || got.Status != from || got.Flagged {
			t.Fatalf("%s flagged = %q flagged=%v (%v), want it left alone", from, got.Status, got.Flagged, err)
		}
	}
	for name, clear := range map[string]func(string) error{
		"acknowledge": st.Acknowledge,
		"new turn":    func(id string) error { return st.SetAcked(id, false) },
		"quick send": func(id string) error {
			current, err := st.Get(id)
			if err != nil {
				return err
			}
			return st.RecordQuickSendForLaunch(current, "go on")
		},
	} {
		st.CreateSession(sample(name, "g1"))
		testenv.Must(t, st.UpdateStatus(name, "idle"))
		testenv.Must(t, st.Flag(name))
		if got, err := st.Get(name); err != nil || got.Status != "waiting" || !got.Flagged {
			t.Fatalf("flagged = %q flagged=%v (%v), want waiting", got.Status, got.Flagged, err)
		}
		testenv.Must(t, clear(name))
		if got, err := st.Get(name); err != nil || got.Status != "idle" || got.Flagged || got.Acked {
			t.Fatalf("%s left %q flagged=%v acked=%v (%v), want idle and unacked", name, got.Status, got.Flagged, got.Acked, err)
		}
	}

	st.CreateSession(sample("archived", "g1"))
	testenv.Must(t, st.UpdateStatus("archived", "idle"))
	testenv.Must(t, st.SetArchived("archived", true))
	testenv.Must(t, st.Flag("archived"))
	if got, err := st.Get("archived"); err != nil || got.Status != "idle" || got.Flagged {
		t.Fatalf("archived flagged = %q flagged=%v (%v), want it left alone", got.Status, got.Flagged, err)
	}
}

// A message typed in after the last poll must keep outdating the status, or a
// wait on that session ends before the agent has seen it.
func TestFlagKeepsWhenTheAgentWasLastSeen(t *testing.T) {
	st := newTestStore(t)
	st.CreateSession(sample("a", "g1"))
	testenv.Must(t, st.UpdateStatus("a", "idle"))
	seen, err := st.Get("a")
	testenv.Must(t, err)
	time.Sleep(5 * time.Millisecond)
	for _, mark := range []func(string) error{st.Flag, st.Acknowledge} {
		testenv.Must(t, mark("a"))
		if got, err := st.Get("a"); err != nil || !got.LastStatusAt.Equal(seen.LastStatusAt) {
			t.Fatalf("%s at %v (%v), want the time still at %v", got.Status, got.LastStatusAt, err, seen.LastStatusAt)
		}
	}
}
