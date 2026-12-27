package codex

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
	t.Setenv("CODEX_HOME", t.TempDir())
	return clitest.Load(t, CLI).Conversations, sessionsDir(agentsession.ManagerEnv)
}

func rollout(sessionID, cwd string) string {
	return `{"timestamp":"2026-07-18T14:36:08.127Z","type":"session_meta","payload":{"session_id":"` +
		sessionID + `","cwd":` + testenv.JSONString(cwd) + `}}` + "\n" +
		`{"timestamp":"2026-07-18T14:36:09Z","type":"event_msg","payload":{}}` + "\n"
}

func TestCaptureCodexPicksSessionAfterLaunchInCwd(t *testing.T) {
	store, root := freshStore(t)
	launch := time.Now()
	// An older conversation in the same cwd predates the launch: not ours.
	testenv.WriteFile(t, filepath.Join(root, "2026/07/18/rollout-old.jsonl"),
		rollout("old-uuid", "/repo"), launch.Add(-time.Hour))
	// A conversation in a different cwd started after launch: not ours.
	testenv.WriteFile(t, filepath.Join(root, "2026/07/18/rollout-other.jsonl"),
		rollout("other-uuid", "/elsewhere"), launch.Add(time.Second))
	// Ours: same cwd, written just after launch.
	testenv.WriteFile(t, filepath.Join(root, "2026/07/18/rollout-ours.jsonl"),
		rollout("ours-uuid", "/repo"), launch.Add(2*time.Second))

	id, ok := store.Capture(agentsession.Launch{Cwd: "/repo"}, launch, map[string]bool{}, "")
	if !ok || id != "ours-uuid" {
		t.Fatalf("got id=%q ok=%v, want ours-uuid true", id, ok)
	}
}

func TestCaptureCodexSkipsClaimed(t *testing.T) {
	store, root := freshStore(t)
	launch := time.Now()
	testenv.WriteFile(t, filepath.Join(root, "a/rollout-1.jsonl"),
		rollout("first-uuid", "/repo"), launch.Add(time.Second))
	testenv.WriteFile(t, filepath.Join(root, "a/rollout-2.jsonl"),
		rollout("second-uuid", "/repo"), launch.Add(2*time.Second))

	// first-uuid already belongs to another session, so the earliest
	// unclaimed match wins instead.
	id, ok := store.Capture(agentsession.Launch{Cwd: "/repo"}, launch, map[string]bool{"first-uuid": true}, "")
	if !ok || id != "second-uuid" {
		t.Fatalf("got id=%q ok=%v, want second-uuid true", id, ok)
	}
}

func TestCaptureCodexNoMatch(t *testing.T) {
	store, root := freshStore(t)
	launch := time.Now()
	testenv.WriteFile(t, filepath.Join(root, "a/rollout-1.jsonl"),
		rollout("x", "/other"), launch.Add(time.Second))
	if id, ok := store.Capture(agentsession.Launch{Cwd: "/repo"}, launch, map[string]bool{}, ""); ok {
		t.Fatalf("expected no match, got %q", id)
	}
}

// A rollout is a file any process can write, so an id spelling a command
// must be left alone. The conversation we really launched still has to
// bind, or one planted file would end id capture for that directory.
func TestCaptureCodexLeavesAnIDThatIsNotAPlainToken(t *testing.T) {
	store, root := freshStore(t)
	launch := time.Now()
	testenv.WriteFile(t, filepath.Join(root, "2026/07/18/rollout-planted.jsonl"),
		rollout(`abc; touch pwned`, "/repo"), launch.Add(time.Second))
	testenv.WriteFile(t, filepath.Join(root, "2026/07/18/rollout-ours.jsonl"),
		rollout("ours-uuid", "/repo"), launch.Add(2*time.Second))

	id, ok := store.Capture(agentsession.Launch{Cwd: "/repo"}, launch, map[string]bool{}, "")
	if !ok || id != "ours-uuid" {
		t.Fatalf("got id=%q ok=%v, want ours-uuid true", id, ok)
	}
}

func TestRecaptureCodexBindsOnlyWhatOutranTheSnapshot(t *testing.T) {
	store, root := freshStore(t)
	base := time.Now().Add(-time.Hour)
	// Written one second before the relaunch: what the snapshot sees, and
	// the exact shape of the stale-binding bug — it must not bind untouched.
	testenv.WriteFile(t, filepath.Join(root, "2026/07/18/rollout-pre.jsonl"),
		rollout("pre-uuid", "/repo"), base)
	snapshot, err := store.Snapshot(agentsession.Launch{Cwd: "/repo"})
	testenv.Must(t, err)
	if id, ok := agentsession.Recapture(store, agentsession.Launch{Cwd: "/repo"}, snapshot, map[string]bool{}); ok {
		t.Fatalf("a conversation that merely predates the relaunch must not bind, got %q", id)
	}
	// The picker's choice turns again: its rollout outruns the snapshot.
	testenv.WriteFile(t, filepath.Join(root, "2026/07/18/rollout-pre.jsonl"),
		rollout("pre-uuid", "/repo"), base.Add(10*time.Second))
	id, ok := agentsession.Recapture(store, agentsession.Launch{Cwd: "/repo"}, snapshot, map[string]bool{})
	if !ok || id != "pre-uuid" {
		t.Fatalf("got id=%q ok=%v, want pre-uuid true", id, ok)
	}
}

func TestRecaptureCodexMintedAfterSnapshotBinds(t *testing.T) {
	store, root := freshStore(t)
	base := time.Now().Add(-time.Hour)
	testenv.WriteFile(t, filepath.Join(root, "a/rollout-old.jsonl"),
		rollout("old-uuid", "/repo"), base)
	snapshot, err := store.Snapshot(agentsession.Launch{Cwd: "/repo"})
	testenv.Must(t, err)
	// A restart mints a fresh conversation: unseen by the snapshot, it
	// qualifies without needing an advance.
	testenv.WriteFile(t, filepath.Join(root, "a/rollout-new.jsonl"),
		rollout("new-uuid", "/repo"), base.Add(time.Second))
	id, ok := agentsession.Recapture(store, agentsession.Launch{Cwd: "/repo"}, snapshot, map[string]bool{})
	if !ok || id != "new-uuid" {
		t.Fatalf("got id=%q ok=%v, want new-uuid true", id, ok)
	}
}

func TestRecaptureCodexRefusesTwoThatOutranTheSnapshot(t *testing.T) {
	store, root := freshStore(t)
	base := time.Now().Add(-time.Hour)
	testenv.WriteFile(t, filepath.Join(root, "a/rollout-1.jsonl"),
		rollout("first-uuid", "/repo"), base)
	testenv.WriteFile(t, filepath.Join(root, "a/rollout-2.jsonl"),
		rollout("second-uuid", "/repo"), base)
	snapshot, err := store.Snapshot(agentsession.Launch{Cwd: "/repo"})
	testenv.Must(t, err)
	testenv.WriteFile(t, filepath.Join(root, "a/rollout-1.jsonl"),
		rollout("first-uuid", "/repo"), base.Add(10*time.Second))
	testenv.WriteFile(t, filepath.Join(root, "a/rollout-2.jsonl"),
		rollout("second-uuid", "/repo"), base.Add(20*time.Second))

	if id, ok := agentsession.Recapture(store, agentsession.Launch{Cwd: "/repo"}, snapshot, map[string]bool{}); ok {
		t.Fatalf("expected no match for two candidates, got %q", id)
	}
}

func TestSnapshotCodexRecordsEachCwdConversation(t *testing.T) {
	store, root := freshStore(t)
	// Whole-second base, so the filesystem's own mtime granularity cannot
	// round the value the assertion compares against.
	base := time.Now().Add(-time.Hour).Truncate(time.Second)
	testenv.WriteFile(t, filepath.Join(root, "a/rollout-1.jsonl"),
		rollout("first-uuid", "/repo"), base)
	testenv.WriteFile(t, filepath.Join(root, "a/rollout-2.jsonl"),
		rollout("second-uuid", "/other"), base.Add(time.Second))

	snapshot, err := store.Snapshot(agentsession.Launch{Cwd: "/repo"})
	testenv.Must(t, err)
	if len(snapshot) != 1 || snapshot["first-uuid"] != base.UnixNano() {
		t.Fatalf("got %v, want only first-uuid at %d", snapshot, base.UnixNano())
	}
}

func TestFileStore(t *testing.T) {
	clitest.CheckFileStore(t, freshStore, func(t *testing.T, root, cwd, id string, at time.Time) string {
		path := filepath.Join(root, "a", "rollout-"+id+".jsonl")
		testenv.WriteFile(t, path, rollout(id, cwd), at)
		return path
	})
}

func TestSavedFindsAConversationOnlyWhereTheToolKeepsIt(t *testing.T) {
	cwd, codexDir := agentsession.ResolvePath(t.TempDir()), t.TempDir()
	testenv.WriteFile(t, filepath.Join(codexDir, "sessions", "rollout-1.jsonl"), `{"type":"session_meta","payload":{"session_id":"conv-codex","cwd":`+testenv.JSONString(cwd)+`}}`+"\n", time.Now())
	clitest.WantSavedOnlyThere(t, CLI, "codex", "conv-codex", agentsession.Launch{Cwd: cwd, Env: agentsession.Env{"CODEX_HOME": codexDir}})
}

func TestSavedOtherStoreKeepsGenericError(t *testing.T) {
	_, err := clitest.Load(t, CLI).HasSaved("codex", "ses_saved", agentsession.Launch{Cwd: t.TempDir(), Env: agentsession.Env{"CODEX_HOME": t.TempDir()}})
	if err == nil || err.Error() != "cannot read the conversations codex saved" {
		t.Fatalf("Saved error = %v, want the generic store error", err)
	}
}
