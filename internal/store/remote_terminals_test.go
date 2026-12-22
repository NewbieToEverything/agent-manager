package store

import "testing"
import "github.com/YoanWai/agent-manager/internal/testenv"

func TestRemoteTerminalOpenerRoundTrip(t *testing.T) {
	st := newTestStore(t)
	if got, err := st.RemoteTerminalOpener("gpu", "t1"); err != nil || got != "" {
		t.Fatalf("unrecorded opener = %q, %v; want empty, nil", got, err)
	}
	testenv.Must(t, st.SetRemoteTerminalOpener("gpu", "t1", "a"))
	if got, err := st.RemoteTerminalOpener("gpu", "t1"); err != nil || got != "a" {
		t.Fatalf("opener = %q, %v; want a", got, err)
	}
	if got, _ := st.RemoteTerminalOpener("box", "t1"); got != "" {
		t.Fatalf("another host's t1 opener = %q, want empty", got)
	}
	testenv.Must(t, st.DeleteRemoteTerminal("gpu", "t1"))
	if got, _ := st.RemoteTerminalOpener("gpu", "t1"); got != "" {
		t.Fatalf("opener after delete = %q, want empty", got)
	}
}

// Session ids are recycled, so a deleted session's remote terminals must
// not pass to whichever session takes its id next.
func TestDeleteDropsRemoteTerminalOpeners(t *testing.T) {
	st := newTestStore(t)
	testenv.Must(t, st.CreateSession(sample("agent", "g1")))
	child := sample("sh", "g1")
	child.ParentID = "agent"
	testenv.Must(t, st.CreateSession(child))
	for id, opener := range map[string]string{"t1": "agent", "t2": "sh", "t3": "other"} {
		testenv.Must(t, st.SetRemoteTerminalOpener("gpu", id, opener))
	}
	testenv.Must(t, st.DeleteChild("sh", "agent", func() error { return nil }))
	testenv.Must(t, st.Delete("agent"))
	for id, want := range map[string]string{"t1": "", "t2": "", "t3": "other"} {
		if got, err := st.RemoteTerminalOpener("gpu", id); err != nil || got != want {
			t.Errorf("opener of %s = %q, %v; want %q", id, got, err, want)
		}
	}
}
