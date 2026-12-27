package muse

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/agentsession"
	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func freshStore(t *testing.T) (store agentsession.Store, root string) {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	return clitest.Load(t, CLI).Conversations, sessionsDir(agentsession.ManagerEnv)
}

func writeSession(t *testing.T, root, relative, id, cwd string, created, modified time.Time) string {
	t.Helper()
	path := filepath.Join(root, relative, "session.jsonl")
	testenv.Must(t, os.MkdirAll(filepath.Dir(path), 0755))
	record := map[string]any{
		"stream":      map[string]string{"kind": "session", "id": id},
		"recorded_at": created.UnixMicro(), "payload_type": "runtime.session.metadata",
		"payload": map[string]any{"record": map[string]string{"workspace_root": cwd}},
	}
	data, err := json.Marshal(record)
	testenv.Must(t, err)
	data = append([]byte("{\"retained_frame\":\"session_permission_transaction\",\"children\":[]}\n"), data...)
	data = append(data, '\n')
	testenv.Must(t, os.WriteFile(path, data, 0600))
	testenv.Must(t, os.Chtimes(path, modified, modified))
	return path
}

func TestMuseCaptureAndRecapture(t *testing.T) {
	store, root := freshStore(t)
	cwd := t.TempDir()
	now := time.Now().Truncate(time.Microsecond)
	writeSession(t, root, "2026/09/09/old", "old", cwd, now.Add(-time.Hour), now)
	writeSession(t, root, "2026/09/09/other", "other", t.TempDir(), now, now)
	writeSession(t, root, "2026/09/09/first/subagent/child", "child", cwd, now, now)
	if id, ok := store.Capture(agentsession.Launch{Cwd: cwd}, now, nil, ""); ok {
		t.Fatalf("captured stale, foreign, or child session %q", id)
	}
	path := writeSession(t, root, "2026/09/09/first", "first", cwd, now, now)
	writeSession(t, root, "2026/09/09/second", "second", cwd, now.Add(time.Second), now.Add(time.Second))
	if id, ok := store.Capture(agentsession.Launch{Cwd: cwd}, now, nil, ""); !ok || id != "first" {
		t.Fatalf("Capture = %q, %v", id, ok)
	}
	if id, ok := store.Capture(agentsession.Launch{Cwd: cwd}, now, map[string]bool{"first": true}, ""); !ok || id != "second" {
		t.Fatalf("claimed Capture = %q, %v", id, ok)
	}
	snapshot, err := store.Snapshot(agentsession.Launch{Cwd: cwd})
	if err != nil || len(snapshot) != 3 {
		t.Fatalf("Snapshot = %v, %v", snapshot, err)
	}
	if id, ok := agentsession.Recapture(store, agentsession.Launch{Cwd: cwd}, snapshot, nil); ok {
		t.Fatalf("recaptured unchanged %q", id)
	}
	later := now.Add(time.Minute)
	testenv.Must(t, os.Chtimes(path, later, later))
	if id, ok := agentsession.Recapture(store, agentsession.Launch{Cwd: cwd}, snapshot, nil); !ok || id != "first" {
		t.Fatalf("Recapture = %q, %v", id, ok)
	}
	if id, ok := agentsession.Recapture(store, agentsession.Launch{Cwd: cwd}, snapshot, map[string]bool{"first": true}); ok {
		t.Fatalf("recaptured claimed %q", id)
	}
	writeSession(t, root, "2026/09/09/third", "third", cwd, later, later)
	if id, ok := agentsession.Recapture(store, agentsession.Launch{Cwd: cwd}, snapshot, nil); ok {
		t.Fatalf("recaptured ambiguous %q", id)
	}
}

func TestMuseMissingAndMalformedStore(t *testing.T) {
	store, _ := freshStore(t)
	if _, err := store.Snapshot(agentsession.Launch{Cwd: "/work"}); err == nil {
		t.Fatal("missing store accepted")
	}
	if _, ok := agentsession.Recapture(store, agentsession.Launch{Cwd: "/work"}, nil, nil); ok {
		t.Fatal("nil snapshot accepted")
	}
	for _, data := range []string{"", "not json\n", `{"payload_type":"runtime.session.metadata"}` + "\n"} {
		path := filepath.Join(t.TempDir(), "session.jsonl")
		testenv.Must(t, os.WriteFile(path, []byte(data), 0600))
		if id, _, _, err := meta(path); err != nil || id != "" {
			t.Fatalf("meta(%q) = %q, %v; want a skipped record", data, id, err)
		}
	}
}

func TestMuseRoot(t *testing.T) {
	home := t.TempDir()
	testenv.SetHome(t, home)
	t.Setenv("XDG_DATA_HOME", "")
	if got := sessionsDir(agentsession.ManagerEnv); got != filepath.Join(home, ".local", "share", "muse", "sessions") {
		t.Fatal(got)
	}
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	if got := sessionsDir(agentsession.ManagerEnv); got != filepath.Join(data, "muse", "sessions") {
		t.Fatal(got)
	}
}

func TestFileStore(t *testing.T) {
	clitest.CheckFileStore(t, freshStore, func(t *testing.T, root, cwd, id string, at time.Time) string {
		return writeSession(t, root, id, id, cwd, at, at)
	})
}

func writeFork(t *testing.T, root, forkID, sourceID string, modified time.Time) {
	t.Helper()
	path := filepath.Join(root, "2026/09/23", forkID, "session.jsonl")
	testenv.Must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	record := `{"stream":{"kind":"session","id":"` + forkID + `"},"payload_type":"session.fork.created",` +
		`"payload":{"fork_session_id":"` + forkID + `","source_session_id":"` + sourceID + `"}}` + "\n"
	testenv.Must(t, os.WriteFile(path, []byte(record), 0o600))
	testenv.Must(t, os.Chtimes(path, modified, modified))
}

func TestMuseForkedFromReadsTheForkOfTheSource(t *testing.T) {
	_, root := freshStore(t)
	forked := time.Now()
	since := forked.Add(-agentsession.ClockSlack)
	writeFork(t, root, "earlier-fork", "source", forked.Add(-time.Hour))
	writeFork(t, root, "other-fork", "other-source", forked)
	writeSession(t, root, "2026/09/23/plain", "plain", t.TempDir(), forked, forked)
	earlier, err := forksOf(agentsession.Launch{}, "source", time.Time{})
	if err != nil || !slices.Equal(earlier, []string{"earlier-fork"}) {
		t.Fatalf("Forks = %v, %v; want only earlier-fork", earlier, err)
	}
	if forks, err := forksOf(agentsession.Launch{}, "source", since); err != nil || len(forks) != 0 {
		t.Fatalf("forks before the fork = %v, %v; want none", forks, err)
	}
	writeFork(t, root, "new-fork", "source", forked.Add(time.Second))
	if forks, err := forksOf(agentsession.Launch{}, "source", since); err != nil || !slices.Equal(forks, []string{"new-fork"}) {
		t.Fatalf("forks since the fork = %v, %v; want new-fork", forks, err)
	}
}

// A fork still in use keeps writing its log, so its mtime says nothing about
// when it was made.
func TestMuseForkedFromSkipsAnEarlierForkStillInUse(t *testing.T) {
	_, root := freshStore(t)
	forked := time.Now()
	since := forked.Add(-agentsession.ClockSlack)
	writeFork(t, root, "busy-fork", "source", forked.Add(-time.Hour))
	earlier, err := forksOf(agentsession.Launch{}, "source", time.Time{})
	testenv.Must(t, err)
	writeFork(t, root, "busy-fork", "source", forked.Add(time.Second))
	if forks, err := forksOf(agentsession.Launch{}, "source", since); err != nil || !slices.Equal(forks, earlier) {
		t.Fatalf("forks since the fork = %v, %v; want only the busy fork", forks, err)
	}
	writeFork(t, root, "new-fork", "source", forked.Add(time.Second))
	if forks, err := forksOf(agentsession.Launch{}, "source", since); err != nil || !slices.Equal(forks, append(earlier, "new-fork")) {
		t.Fatalf("forks since the fork = %v, %v; want the busy fork and new-fork", forks, err)
	}
}
