package store

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func connectionNames(t *testing.T, st *Store) []string {
	t.Helper()
	connections, err := st.Connections()
	if err != nil {
		t.Fatalf("connections: %v", err)
	}
	var names []string
	for _, c := range connections {
		names = append(names, c.Name)
	}
	return names
}

func TestConnectionsListInTheOrderAdded(t *testing.T) {
	st := newTestStore(t)
	for _, c := range []Connection{
		{Name: "zeta", Destination: "me@zeta"},
		{Name: "alpha", Destination: "alpha-alias", Binary: "/opt/am/agent-manager"},
		{Name: "mid", Destination: "me@mid"},
	} {
		if err := st.AddConnection(c); err != nil {
			t.Fatalf("add %s: %v", c.Name, err)
		}
	}
	got, err := st.Connections()
	if err != nil {
		t.Fatalf("connections: %v", err)
	}
	want := []Connection{
		{Name: "zeta", Destination: "me@zeta"},
		{Name: "alpha", Destination: "alpha-alias", Binary: "/opt/am/agent-manager"},
		{Name: "mid", Destination: "me@mid"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("connections = %v, want %v", got, want)
	}
}

func TestAddConnectionRefusesATakenName(t *testing.T) {
	st := newTestStore(t)
	if err := st.AddConnection(Connection{Name: "box", Destination: "me@one"}); err != nil {
		t.Fatalf("add: %v", err)
	}
	err := st.AddConnection(Connection{Name: "box", Destination: "me@two"})
	if !errors.Is(err, ErrConnectionTaken) {
		t.Fatalf("duplicate add err = %v, want ErrConnectionTaken", err)
	}
	got, _ := st.Connections()
	if len(got) != 1 || got[0].Destination != "me@one" {
		t.Fatalf("connections after refused add = %v", got)
	}
}

func TestUpdateConnectionKeepsItsPlace(t *testing.T) {
	st := newTestStore(t)
	for _, name := range []string{"a", "b", "c"} {
		if err := st.AddConnection(Connection{Name: name, Destination: name + "-host"}); err != nil {
			t.Fatalf("add %s: %v", name, err)
		}
	}
	if err := st.UpdateConnection("b", Connection{Name: "renamed", Destination: "new-host"}); err != nil {
		t.Fatalf("update: %v", err)
	}
	got, _ := st.Connections()
	want := []Connection{{"a", "a-host", ""}, {"renamed", "new-host", ""}, {"c", "c-host", ""}}
	if !slices.Equal(got, want) {
		t.Fatalf("connections = %v, want %v", got, want)
	}
	if err := st.UpdateConnection("renamed", Connection{Name: "renamed", Destination: "other", Binary: "~/bin/am"}); err != nil {
		t.Fatalf("update destination and path: %v", err)
	}
	if got, _ := st.Connections(); got[1] != (Connection{"renamed", "other", "~/bin/am"}) {
		t.Fatalf("after destination change = %v", got)
	}
}

func TestUpdateConnectionRefusesRenameOntoATakenName(t *testing.T) {
	st := newTestStore(t)
	st.AddConnection(Connection{Name: "a", Destination: "a-host"})
	st.AddConnection(Connection{Name: "b", Destination: "b-host"})
	err := st.UpdateConnection("a", Connection{Name: "b", Destination: "x"})
	if !errors.Is(err, ErrConnectionTaken) {
		t.Fatalf("rename onto taken err = %v, want ErrConnectionTaken", err)
	}
	got, _ := st.Connections()
	want := []Connection{{"a", "a-host", ""}, {"b", "b-host", ""}}
	if !slices.Equal(got, want) {
		t.Fatalf("connections = %v, want %v", got, want)
	}
}

func TestUpdateAndDeleteReportAMissingConnection(t *testing.T) {
	st := newTestStore(t)
	if err := st.UpdateConnection("ghost", Connection{Name: "ghost", Destination: "x"}); !errors.Is(err, ErrConnectionNotFound) {
		t.Fatalf("update missing err = %v", err)
	}
	if err := st.DeleteConnection("ghost"); !errors.Is(err, ErrConnectionNotFound) {
		t.Fatalf("delete missing err = %v", err)
	}
}

func TestDeleteConnectionLeavesTheRestInOrder(t *testing.T) {
	st := newTestStore(t)
	for _, name := range []string{"a", "b", "c"} {
		st.AddConnection(Connection{Name: name, Destination: name})
	}
	if err := st.DeleteConnection("b"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := st.AddConnection(Connection{Name: "d", Destination: "d"}); err != nil {
		t.Fatalf("add after delete: %v", err)
	}
	if got := connectionNames(t, st); !slices.Equal(got, []string{"a", "c", "d"}) {
		t.Fatalf("names = %v", got)
	}
}

func TestConnectionsSurviveReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	st, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := st.AddConnection(Connection{Name: "box", Destination: "me@box"}); err != nil {
		t.Fatalf("add: %v", err)
	}
	st.Close()
	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	t.Cleanup(func() { reopened.Close() })
	if got := connectionNames(t, reopened); !slices.Equal(got, []string{"box"}) {
		t.Fatalf("names after reopen = %v", got)
	}
}

func TestConnectionRenameKeepsAndRemovalDropsTerminalOpeners(t *testing.T) {
	st := newTestStore(t)
	testenv.Must(t, st.AddConnection(Connection{Name: "box", Destination: "me@box"}))
	testenv.Must(t, st.SetRemoteTerminalOpener("box", "t1", "cafe"))
	testenv.Must(t, st.UpdateConnection("box", Connection{Name: "lab", Destination: "me@box"}))
	if opener, err := st.RemoteTerminalOpener("lab", "t1"); err != nil || opener != "cafe" {
		t.Fatalf("opener after rename = %q, %v", opener, err)
	}
	testenv.Must(t, st.DeleteConnection("lab"))
	if opener, err := st.RemoteTerminalOpener("lab", "t1"); err != nil || opener != "" {
		t.Fatalf("opener after removal = %q, %v", opener, err)
	}
}

func TestSwapConnectionOrderSurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	st, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	for _, name := range []string{"a", "b", "c"} {
		st.AddConnection(Connection{Name: name, Destination: name})
	}
	saved, err := st.SwapConnectionOrder("a", "c")
	if err != nil {
		t.Fatalf("swap: %v", err)
	}
	want := []Connection{{Name: "c", Destination: "c"}, {Name: "b", Destination: "b"}, {Name: "a", Destination: "a"}}
	if !slices.Equal(saved, want) {
		t.Fatalf("saved = %v, want %v", saved, want)
	}
	st.Close()
	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	if got := connectionNames(t, reopened); !slices.Equal(got, []string{"c", "b", "a"}) {
		t.Fatalf("names = %v", got)
	}
}

// Rows that tie on position list by name, so exchanging the two positions
// alone would move neither.
func TestSwapConnectionOrderBreaksTies(t *testing.T) {
	st := newTestStore(t)
	for _, name := range []string{"a", "b", "c"} {
		st.AddConnection(Connection{Name: name, Destination: name})
	}
	if _, err := st.db.Exec(`UPDATE connections SET position = 0`); err != nil {
		t.Fatalf("tie: %v", err)
	}
	if _, err := st.SwapConnectionOrder("a", "b"); err != nil {
		t.Fatalf("swap: %v", err)
	}
	if got := connectionNames(t, st); !slices.Equal(got, []string{"b", "a", "c"}) {
		t.Fatalf("names = %v", got)
	}
}

func TestSwapConnectionOrderRefusesAMissingConnection(t *testing.T) {
	st := newTestStore(t)
	for _, name := range []string{"a", "b"} {
		st.AddConnection(Connection{Name: name, Destination: name})
	}
	for _, pair := range [][2]string{{"a", "ghost"}, {"ghost", "a"}} {
		if saved, err := st.SwapConnectionOrder(pair[0], pair[1]); saved != nil || !errors.Is(err, ErrConnectionNotFound) {
			t.Errorf("swap %v err = %v", pair, err)
		}
	}
	if got := connectionNames(t, st); !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("names = %v", got)
	}
}

func TestSwapConnectionOrderRollsBackOnWriteFailure(t *testing.T) {
	st := newTestStore(t)
	for _, name := range []string{"a", "b", "c"} {
		if err := st.AddConnection(Connection{Name: name, Destination: name}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.db.Exec(`CREATE TRIGGER refuse_connection_order BEFORE UPDATE OF position ON connections
		WHEN old.name = 'a' BEGIN SELECT RAISE(FAIL, 'refused'); END`); err != nil {
		t.Fatal(err)
	}
	if saved, err := st.SwapConnectionOrder("a", "c"); err == nil || saved != nil {
		t.Fatalf("failed swap returned %v, %v", saved, err)
	}
	if got := connectionNames(t, st); !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Fatalf("failed swap changed order: %v", got)
	}
}
