package cursor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/agentsession"
	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func freshStore(t *testing.T) (store agentsession.Store, root string) {
	t.Helper()
	t.Setenv("CURSOR_CONFIG_DIR", t.TempDir())
	return clitest.Load(t, CLI).Conversations, configDir(agentsession.ManagerEnv)
}

func writeChat(t *testing.T, root, hashedPath, id, metaCwd string, created, updated int64) {
	t.Helper()
	dir := filepath.Join(root, "chats", chatBucket(hashedPath), id)
	testenv.Must(t, os.MkdirAll(dir, 0o755))
	meta := chatMeta{CreatedAtMs: created, UpdatedAtMs: updated, Cwd: metaCwd}
	data, err := json.Marshal(meta)
	testenv.Must(t, err)
	testenv.Must(t, os.WriteFile(filepath.Join(dir, "meta.json"), data, 0o644))
}

func TestCaptureCursorReadsTheChatCreatedAfterLaunch(t *testing.T) {
	store, root := freshStore(t)
	workspace := t.TempDir()
	launched := time.UnixMilli(1_700_000_000_000)
	oldID := "11111111-1111-4111-8111-111111111111"
	newID := "22222222-2222-4222-8222-222222222222"
	writeChat(t, root, workspace, oldID, workspace, launched.Add(-time.Minute).UnixMilli(), launched.UnixMilli())
	writeChat(t, root, workspace, newID, workspace, launched.Add(time.Second).UnixMilli(), launched.Add(2*time.Second).UnixMilli())
	writeChat(t, root, workspace, "33333333-3333-4333-8333-333333333333", filepath.Join(workspace, "other"), launched.Add(time.Second).UnixMilli(), launched.Add(time.Second).UnixMilli())

	id, ok := store.Capture(agentsession.Launch{Cwd: workspace}, launched, nil, "")
	if !ok || id != newID {
		t.Fatalf("Capture = %q %v, want %s", id, ok, newID)
	}
	id, ok = store.Capture(agentsession.Launch{Cwd: workspace}, launched, map[string]bool{newID: true}, "")
	if ok {
		t.Fatalf("Capture of a claimed chat = %q", id)
	}
}

func TestCaptureCursorFindsAChatStoredUnderTheRealPath(t *testing.T) {
	store, root := freshStore(t)
	real := filepath.Join(t.TempDir(), "real")
	testenv.Must(t, os.Mkdir(real, 0o755))
	link := filepath.Join(t.TempDir(), "link")
	testenv.Must(t, os.Symlink(real, link))
	resolved := agentsession.ResolvePath(link)
	id := "44444444-4444-4444-8444-444444444444"
	created := time.Now().UnixMilli()
	writeChat(t, root, resolved, id, resolved, created, created)

	got, ok := store.Capture(agentsession.Launch{Cwd: link}, time.UnixMilli(created-1000), nil, "")
	if !ok || got != id {
		t.Fatalf("Capture through the link = %q %v, want %s (resolved %s)", got, ok, id, resolved)
	}
}

func TestCaptureCursorWaitsUntilMetaExists(t *testing.T) {
	store, root := freshStore(t)
	workspace := t.TempDir()
	id := "55555555-5555-4555-8555-555555555555"
	dir := filepath.Join(root, "chats", chatBucket(workspace), id)
	testenv.Must(t, os.MkdirAll(dir, 0o755))
	if _, ok := store.Capture(agentsession.Launch{Cwd: workspace}, time.Now().Add(-time.Minute), nil, ""); ok {
		t.Fatal("Capture succeeded with no meta.json")
	}
}

func TestCaptureCursorSkipsMalformedMetadata(t *testing.T) {
	store, root := freshStore(t)
	cwd := t.TempDir()
	now := time.Now()
	good := "11111111-1111-4111-8111-111111111111"
	bad := "22222222-2222-4222-8222-222222222222"
	writeChat(t, root, cwd, good, cwd, now.UnixMilli(), now.UnixMilli())
	writeChat(t, root, cwd, bad, cwd, now.UnixMilli(), now.UnixMilli())
	for _, data := range []string{`{`, `{"createdAtMs":"broken"}`} {
		testenv.Must(t, os.WriteFile(filepath.Join(root, "chats", chatBucket(cwd), bad, "meta.json"), []byte(data), 0o600))
		if id, ok := store.Capture(agentsession.Launch{Cwd: cwd}, now, nil, ""); !ok || id != good {
			t.Fatalf("malformed sibling blocked capture. Got %q %v", id, ok)
		}
		if ids, err := store.Snapshot(agentsession.Launch{Cwd: cwd}); err != nil || len(ids) != 1 {
			t.Fatalf("malformed sibling blocked snapshot. Got %v %v", ids, err)
		}
	}
}

func TestRecaptureCursorBindsTheChatThatMoved(t *testing.T) {
	store, root := freshStore(t)
	workspace := t.TempDir()
	kept := "66666666-6666-4666-8666-666666666666"
	moved := "77777777-7777-4777-8777-777777777777"
	writeChat(t, root, workspace, kept, workspace, 1_000, 2_000)
	writeChat(t, root, workspace, moved, workspace, 1_000, 2_000)
	snapshot, err := store.Snapshot(agentsession.Launch{Cwd: workspace})
	testenv.Must(t, err)
	writeChat(t, root, workspace, moved, workspace, 1_000, 3_000)
	id, ok := agentsession.Recapture(store, agentsession.Launch{Cwd: workspace}, snapshot, nil)
	if !ok || id != moved {
		t.Fatalf("Recapture = %q %v, want %s", id, ok, moved)
	}
	writeChat(t, root, workspace, kept, workspace, 1_000, 4_000)
	if _, ok := agentsession.Recapture(store, agentsession.Launch{Cwd: workspace}, snapshot, nil); ok {
		t.Fatal("Recapture bound a chat when two had moved")
	}
}

func TestCursorConfigDirFollowsTheEnvThenXDGThenHome(t *testing.T) {
	home := t.TempDir()
	testenv.SetHome(t, home)
	t.Setenv("CURSOR_CONFIG_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	if got, want := configDir(agentsession.ManagerEnv), filepath.Join(home, ".cursor"); got != want {
		t.Fatalf("config dir = %q, want %q", got, want)
	}
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	if got, want := configDir(agentsession.ManagerEnv), filepath.Join(xdg, "cursor"); got != want {
		t.Fatalf("config dir = %q, want %q", got, want)
	}
	explicit := t.TempDir()
	t.Setenv("CURSOR_CONFIG_DIR", "  "+explicit+"  ")
	if got := configDir(agentsession.ManagerEnv); got != explicit {
		t.Fatalf("config dir = %q, want %q", got, explicit)
	}
}
