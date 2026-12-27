package gemini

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
	return clitest.Load(t, CLI).Conversations, tmpDir(agentsession.ManagerEnv)
}

// sessionFixture is the header line of a gemini session file; the
// capturer and resolver only read this first line.
func sessionFixture(sessionID, projectHash string) string {
	return `{"sessionId":"` + sessionID + `","projectHash":"` + projectHash +
		`","startTime":"2026-08-06T00:00:00.000Z","lastUpdated":"2026-08-06T00:00:00.000Z","kind":"main"}` + "\n"
}

func TestCaptureGeminiPicksSessionAfterLaunchInCwd(t *testing.T) {
	store, root := freshStore(t)
	launch := time.Now()
	oursHash := projectHash("/repo")
	otherHash := projectHash("/elsewhere")
	// An older conversation in the same project predates the launch: not ours.
	testenv.WriteFile(t, filepath.Join(root, "proj/chats/session-1-old.jsonl"),
		sessionFixture("old-uuid", oursHash), launch.Add(-time.Hour))
	// A conversation in a different project started after launch: not ours.
	testenv.WriteFile(t, filepath.Join(root, "proj/chats/session-2-other.jsonl"),
		sessionFixture("other-uuid", otherHash), launch.Add(time.Second))
	// Ours: matching project hash, written just after launch.
	testenv.WriteFile(t, filepath.Join(root, "proj/chats/session-3-ours.jsonl"),
		sessionFixture("ours-uuid", oursHash), launch.Add(2*time.Second))

	id, ok := store.Capture(agentsession.Launch{Cwd: "/repo"}, launch, map[string]bool{}, "")
	if !ok || id != "ours-uuid" {
		t.Fatalf("got id=%q ok=%v, want ours-uuid true", id, ok)
	}
}

func TestCaptureGeminiSkipsClaimed(t *testing.T) {
	store, root := freshStore(t)
	launch := time.Now()
	hash := projectHash("/repo")
	testenv.WriteFile(t, filepath.Join(root, "p/chats/session-1.jsonl"),
		sessionFixture("first-uuid", hash), launch.Add(time.Second))
	testenv.WriteFile(t, filepath.Join(root, "p/chats/session-2.jsonl"),
		sessionFixture("second-uuid", hash), launch.Add(2*time.Second))

	// first-uuid already belongs to another session, so the earliest
	// unclaimed match wins instead.
	id, ok := store.Capture(agentsession.Launch{Cwd: "/repo"}, launch, map[string]bool{"first-uuid": true}, "")
	if !ok || id != "second-uuid" {
		t.Fatalf("got id=%q ok=%v, want second-uuid true", id, ok)
	}
}

func TestCaptureGeminiLeavesAnIDThatIsNotAPlainToken(t *testing.T) {
	store, root := freshStore(t)
	launch := time.Now()
	hash := projectHash("/repo")
	testenv.WriteFile(t, filepath.Join(root, "proj/chats/session-1-planted.jsonl"),
		sessionFixture(`abc; touch pwned`, hash), launch.Add(time.Second))
	testenv.WriteFile(t, filepath.Join(root, "proj/chats/session-2-ours.jsonl"),
		sessionFixture("ours-uuid", hash), launch.Add(2*time.Second))

	id, ok := store.Capture(agentsession.Launch{Cwd: "/repo"}, launch, map[string]bool{}, "")
	if !ok || id != "ours-uuid" {
		t.Fatalf("got id=%q ok=%v, want ours-uuid true", id, ok)
	}
}

func TestRecaptureGeminiBindsOnlyWhatOutranTheSnapshot(t *testing.T) {
	store, root := freshStore(t)
	base := time.Now().Add(-time.Hour)
	oursHash := projectHash("/repo")
	otherHash := projectHash("/elsewhere")
	testenv.WriteFile(t, filepath.Join(root, "proj/chats/session-1-old.jsonl"),
		sessionFixture("old-uuid", oursHash), base)
	testenv.WriteFile(t, filepath.Join(root, "proj/chats/session-2-other.jsonl"),
		sessionFixture("other-uuid", otherHash), base)
	snapshot, err := store.Snapshot(agentsession.Launch{Cwd: "/repo"})
	testenv.Must(t, err)
	if id, ok := agentsession.Recapture(store, agentsession.Launch{Cwd: "/repo"}, snapshot, map[string]bool{}); ok {
		t.Fatalf("a conversation that merely predates the relaunch must not bind, got %q", id)
	}
	testenv.WriteFile(t, filepath.Join(root, "proj/chats/session-1-old.jsonl"),
		sessionFixture("old-uuid", oursHash), base.Add(10*time.Second))
	id, ok := agentsession.Recapture(store, agentsession.Launch{Cwd: "/repo"}, snapshot, map[string]bool{})
	if !ok || id != "old-uuid" {
		t.Fatalf("got id=%q ok=%v, want old-uuid true", id, ok)
	}
}

func TestRecaptureGeminiRefusesTwoThatOutranTheSnapshot(t *testing.T) {
	store, root := freshStore(t)
	base := time.Now().Add(-time.Hour)
	hash := projectHash("/repo")
	testenv.WriteFile(t, filepath.Join(root, "p/chats/session-1.jsonl"),
		sessionFixture("first-uuid", hash), base)
	testenv.WriteFile(t, filepath.Join(root, "p/chats/session-2.jsonl"),
		sessionFixture("second-uuid", hash), base)
	snapshot, err := store.Snapshot(agentsession.Launch{Cwd: "/repo"})
	testenv.Must(t, err)
	testenv.WriteFile(t, filepath.Join(root, "p/chats/session-1.jsonl"),
		sessionFixture("first-uuid", hash), base.Add(10*time.Second))
	testenv.WriteFile(t, filepath.Join(root, "p/chats/session-2.jsonl"),
		sessionFixture("second-uuid", hash), base.Add(20*time.Second))

	if id, ok := agentsession.Recapture(store, agentsession.Launch{Cwd: "/repo"}, snapshot, map[string]bool{}); ok {
		t.Fatalf("expected no match for two candidates, got %q", id)
	}
}

func TestFileStore(t *testing.T) {
	clitest.CheckFileStore(t, freshStore, func(t *testing.T, root, cwd, id string, at time.Time) string {
		path := filepath.Join(root, "project", "chats", "session-"+id+".jsonl")
		testenv.WriteFile(t, path, sessionFixture(id, projectHash(cwd)), at)
		return path
	})
}

func TestSavedReadsTheHomeAndProfileTheLaunchSelects(t *testing.T) {
	cwd, geminiHome := agentsession.ResolvePath(t.TempDir()), t.TempDir()
	testenv.WriteFile(t, filepath.Join(geminiHome, ".gemini", "tmp", "w", "chats", "session-1.jsonl"), `{"sessionId":"conv-gemini","projectHash":"`+projectHash(cwd)+`"}`+"\n", time.Now())
	launch := agentsession.Launch{Cwd: cwd, Env: agentsession.Env{"GEMINI_CLI_HOME": geminiHome}}
	if saved, err := clitest.Load(t, CLI).HasSaved("gemini", "conv-gemini", launch); err != nil || !saved {
		t.Errorf("conv-gemini under %+v = %v %v, want saved", launch, saved, err)
	}
}

func TestGeminiSessionFileInResolvesByID(t *testing.T) {
	_, root := freshStore(t)
	resolve := clitest.Load(t, CLI).SessionFile
	id := "aaaa1111-2222-3333-4444-555566667777"
	path := filepath.Join(root, "proj/chats/session-1786000000000-aaaa1111.jsonl")
	testenv.WriteFile(t, path, sessionFixture(id, projectHash("/repo")), time.Now())

	got, err := resolve(agentsession.Launch{}, id)
	if err != nil || got != path {
		t.Fatalf("got %q err=%v, want %q", got, err, path)
	}

	if _, err := resolve(agentsession.Launch{}, "bbbb9999-0000-0000-0000-000000000000"); err == nil {
		t.Fatal("expected an error for an unknown conversation id")
	}
}
