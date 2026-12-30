package store

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestSessionRunLockLeavesOtherSessionsFree(t *testing.T) {
	st := newTestStore(t)
	release, err := st.LockSessionRun("first")
	testenv.Must(t, err)
	defer release()
	other, err := st.LockSessionRun("second")
	testenv.Must(t, err)
	other()
}

func TestProfileLockPropagatesOpenFailure(t *testing.T) {
	if _, ok, err := TryProfileLock(filepath.Join(t.TempDir(), "missing", "lock")); !errors.Is(err, os.ErrNotExist) || ok {
		t.Fatalf("lock in a missing directory: acquired=%v err=%v", ok, err)
	}
}

func newTestStore(t *testing.T) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	st, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func sample(id, group string) Session {
	return Session{ID: id, Name: "n-" + id, Tool: "claude", Cwd: "/tmp", Group: group, Status: "idle"}
}

// Environment profiles keep tokens in the database, so neither a fresh one
// nor one an earlier release created world-readable is left open to other
// local users, its WAL included.
func TestOpenLeavesTheDatabaseToItsOwner(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows file modes carry no group or other bits")
	}
	path := filepath.Join(t.TempDir(), "state.db")
	st, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	st.Close()
	testenv.Must(t, os.WriteFile(path+"-wal", nil, 0o644))
	for _, name := range []string{path, path + "-wal"} {
		testenv.Must(t, os.Chmod(name, 0o644))
	}
	if st, err = Open(path); err != nil {
		t.Fatalf("reopen: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	for _, name := range []string{path, path + "-wal", path + "-shm"} {
		info, err := os.Stat(name)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode = %v, %v; want 0600", filepath.Base(name), info, err)
		}
	}
}
