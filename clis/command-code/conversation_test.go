package commandcode

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/agentsession"
	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func freshStore(t *testing.T) (store agentsession.Store, root string) {
	t.Helper()
	testenv.SetHome(t, t.TempDir())
	return clitest.Load(t, CLI).Conversations, projectsDir(agentsession.ManagerEnv)
}

func transcript(sessionID, cwd string) string {
	return `{"type":"session","id":"` + sessionID + `","cwd":` + testenv.JSONString(cwd) +
		`,"timestamp":"2026-08-22T19:22:37.338Z","version":3}` + "\n" +
		`{"role":"user","content":[{"type":"text","text":"hi"}]}` + "\n"
}

// A forked transcript keeps the parent's id and mints its own under
// sessionId, the shape cmd 1.32.2 writes for `--fork-session`.
func forkTranscript(parentID, sessionID, cwd string) string {
	return `{"type":"session","version":3,"id":"` + parentID +
		`","timestamp":"2026-08-25T17:03:30.026Z","cwd":"` + cwd +
		`","sessionId":"` + sessionID + `"}` + "\n" +
		`{"role":"user","content":[{"type":"text","text":"hi"}]}` + "\n"
}

func TestCaptureCommandCodeForkPrefersSessionID(t *testing.T) {
	store, root := freshStore(t)
	launch := time.Now()
	testenv.WriteFile(t, filepath.Join(root, "a", "fork.jsonl"),
		forkTranscript("parent-uuid", "fork-uuid", "/repo"), launch.Add(time.Second))

	id, ok := store.Capture(agentsession.Launch{Cwd: "/repo"}, launch, map[string]bool{"parent-uuid": true}, "")
	if !ok || id != "fork-uuid" {
		t.Fatalf("got id=%q ok=%v, want fork-uuid true", id, ok)
	}
}

func TestCaptureCommandCodePicksSessionAfterLaunchInCwd(t *testing.T) {
	store, root := freshStore(t)
	launch := time.Now()
	// An older conversation in the same cwd predates the launch: not ours.
	testenv.WriteFile(t, filepath.Join(root, "old-project", "old.jsonl"),
		transcript("old-uuid", "/repo"), launch.Add(-time.Hour))
	// A conversation in a different cwd started after launch: not ours.
	testenv.WriteFile(t, filepath.Join(root, "other-project", "other.jsonl"),
		transcript("other-uuid", "/elsewhere"), launch.Add(time.Second))
	// Ours: same cwd, written just after launch.
	testenv.WriteFile(t, filepath.Join(root, "repo-project", "ours.jsonl"),
		transcript("ours-uuid", "/repo"), launch.Add(2*time.Second))

	id, ok := store.Capture(agentsession.Launch{Cwd: "/repo"}, launch, map[string]bool{}, "")
	if !ok || id != "ours-uuid" {
		t.Fatalf("got id=%q ok=%v, want ours-uuid true", id, ok)
	}
}

func TestCaptureCommandCodeSkipsClaimed(t *testing.T) {
	store, root := freshStore(t)
	launch := time.Now()
	testenv.WriteFile(t, filepath.Join(root, "a", "1.jsonl"),
		transcript("first-uuid", "/repo"), launch.Add(time.Second))
	testenv.WriteFile(t, filepath.Join(root, "a", "2.jsonl"),
		transcript("second-uuid", "/repo"), launch.Add(2*time.Second))

	// first-uuid already belongs to another session, so the earliest
	// unclaimed match wins instead.
	id, ok := store.Capture(agentsession.Launch{Cwd: "/repo"}, launch, map[string]bool{"first-uuid": true}, "")
	if !ok || id != "second-uuid" {
		t.Fatalf("got id=%q ok=%v, want second-uuid true", id, ok)
	}
}

func TestCaptureCommandCodeNoMatch(t *testing.T) {
	store, root := freshStore(t)
	launch := time.Now()
	testenv.WriteFile(t, filepath.Join(root, "a", "1.jsonl"),
		transcript("x", "/other"), launch.Add(time.Second))
	if id, ok := store.Capture(agentsession.Launch{Cwd: "/repo"}, launch, map[string]bool{}, ""); ok {
		t.Fatalf("expected no match, got %q", id)
	}
}

func TestCaptureCommandCodeSkipsMalformedTranscripts(t *testing.T) {
	store, root := freshStore(t)
	launch := time.Now()
	// A corrupt first line does not parse: not ours.
	testenv.WriteFile(t, filepath.Join(root, "a", "broken.jsonl"),
		`{"type":"session","id":`+"\n", launch.Add(time.Second))
	// A record that is not a session header does not count either.
	testenv.WriteFile(t, filepath.Join(root, "a", "legacy.jsonl"),
		`{"type":"message","id":"legacy-uuid","cwd":"/repo"}`+"\n", launch.Add(2*time.Second))
	// Ours: a valid session record written after launch.
	testenv.WriteFile(t, filepath.Join(root, "a", "ours.jsonl"),
		transcript("ours-uuid", "/repo"), launch.Add(3*time.Second))

	id, ok := store.Capture(agentsession.Launch{Cwd: "/repo"}, launch, map[string]bool{}, "")
	if !ok || id != "ours-uuid" {
		t.Fatalf("got id=%q ok=%v, want ours-uuid true", id, ok)
	}
}

func TestRecaptureCommandCodeBindsOnlyWhatOutranTheSnapshot(t *testing.T) {
	store, root := freshStore(t)
	base := time.Now().Add(-time.Hour)
	testenv.WriteFile(t, filepath.Join(root, "old-project", "old.jsonl"),
		transcript("old-uuid", "/repo"), base)
	snapshot, err := store.Snapshot(agentsession.Launch{Cwd: "/repo"})
	testenv.Must(t, err)
	if id, ok := agentsession.Recapture(store, agentsession.Launch{Cwd: "/repo"}, snapshot, map[string]bool{}); ok {
		t.Fatalf("a conversation that merely predates the relaunch must not bind, got %q", id)
	}
	// The picked conversation's transcript appends on the resumed turn.
	testenv.WriteFile(t, filepath.Join(root, "old-project", "old.jsonl"),
		transcript("old-uuid", "/repo"), base.Add(10*time.Second))
	id, ok := agentsession.Recapture(store, agentsession.Launch{Cwd: "/repo"}, snapshot, map[string]bool{})
	if !ok || id != "old-uuid" {
		t.Fatalf("got id=%q ok=%v, want old-uuid true", id, ok)
	}
}

func TestRecaptureCommandCodeRefusesTwoThatOutranTheSnapshot(t *testing.T) {
	store, root := freshStore(t)
	base := time.Now().Add(-time.Hour)
	testenv.WriteFile(t, filepath.Join(root, "a", "1.jsonl"),
		transcript("first-uuid", "/repo"), base)
	testenv.WriteFile(t, filepath.Join(root, "a", "2.jsonl"),
		transcript("second-uuid", "/repo"), base)
	snapshot, err := store.Snapshot(agentsession.Launch{Cwd: "/repo"})
	testenv.Must(t, err)
	testenv.WriteFile(t, filepath.Join(root, "a", "1.jsonl"),
		transcript("first-uuid", "/repo"), base.Add(10*time.Second))
	testenv.WriteFile(t, filepath.Join(root, "a", "2.jsonl"),
		transcript("second-uuid", "/repo"), base.Add(20*time.Second))

	if id, ok := agentsession.Recapture(store, agentsession.Launch{Cwd: "/repo"}, snapshot, map[string]bool{}); ok {
		t.Fatalf("expected no match for two candidates, got %q", id)
	}
}

func TestFileStore(t *testing.T) {
	clitest.CheckFileStore(t, freshStore, func(t *testing.T, root, cwd, id string, at time.Time) string {
		path := filepath.Join(root, "project", id+".jsonl")
		testenv.WriteFile(t, path, transcript(id, cwd), at)
		return path
	})
}
