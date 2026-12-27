package omp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/agentsession"
	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func freshStore(t *testing.T) (store agentsession.Store, root string) {
	t.Helper()
	t.Setenv("PI_CODING_AGENT_DIR", t.TempDir())
	return clitest.Load(t, CLI).Conversations, sessionsDir(agentsession.ManagerEnv)
}

// writeSession writes a session file the way omp 18 does: a fixed-width
// title slot record, then the session header, then the conversation.
func writeSession(t *testing.T, dir, id, cwd string, created, modified time.Time) string {
	t.Helper()
	testenv.Must(t, os.MkdirAll(dir, 0o755))
	title, err := json.Marshal(map[string]any{"type": "title", "v": 1, "title": "", "updatedAt": created.Format(time.RFC3339Nano), "pad": strings.Repeat(" ", 120)})
	testenv.Must(t, err)
	header, err := json.Marshal(map[string]any{"type": "session", "version": 3, "id": id, "timestamp": created.UTC().Format("2006-01-02T15:04:05.000Z"), "cwd": cwd})
	testenv.Must(t, err)
	path := sessionPath(dir, id, created)
	body := string(title) + "\n" + string(header) + "\n" + `{"type":"message","message":{"role":"assistant"}}` + "\n"
	testenv.Must(t, os.WriteFile(path, []byte(body), 0o600))
	testenv.Must(t, os.Chtimes(path, modified, modified))
	return path
}

// writeBreadcrumb writes the file omp keeps per terminal: the cwd, the
// session file, then "fresh" until that file is written.
func writeBreadcrumb(t *testing.T, tty, cwd, sessionFile string, fresh bool, modified time.Time) {
	t.Helper()
	dir := filepath.Join(filepath.Dir(sessionsDir(agentsession.ManagerEnv)), "terminal-sessions")
	testenv.Must(t, os.MkdirAll(dir, 0o755))
	body := cwd + "\n" + sessionFile + "\n"
	if fresh {
		body += "fresh\n"
	}
	body += "cwdstat 44 455492\n"
	path := filepath.Join(dir, strings.ReplaceAll(strings.TrimPrefix(tty, "/dev/"), "/", "-"))
	testenv.Must(t, os.WriteFile(path, []byte(body), 0o600))
	testenv.Must(t, os.Chtimes(path, modified, modified))
}

// sessionPath names a session file the way omp does: <ISO time with : and . as
// ->_<id>.jsonl.
func sessionPath(dir, id string, created time.Time) string {
	stamp := strings.NewReplacer(":", "-", ".", "-").Replace(created.UTC().Format("2006-01-02T15:04:05.000Z"))
	return filepath.Join(dir, stamp+"_"+id+".jsonl")
}

// Two sessions share a directory and the later launch answers first: the
// earlier one must not take that conversation. Each pane's breadcrumb names
// its own session file, and a fresh one (nothing written yet) binds nothing.
func TestOmpCaptureReadsThePaneBreadcrumb(t *testing.T) {
	store, root := freshStore(t)
	cwd := t.TempDir()
	here := filepath.Join(root, "-project")
	now := time.Now().Truncate(time.Millisecond)
	const (
		firstID  = "01a0e200-0000-7000-8000-000000000004"
		secondID = "01a0e200-0000-7000-8000-000000000005"
	)
	secondFile := writeSession(t, here, secondID, cwd, now.Add(time.Second), now.Add(2*time.Second))
	firstFile := sessionPath(here, firstID, now)
	writeBreadcrumb(t, "/dev/pts/3", cwd, firstFile, true, now)
	writeBreadcrumb(t, "/dev/pts/4", cwd, secondFile, false, now.Add(2*time.Second))
	if id, ok := store.Capture(agentsession.Launch{Cwd: cwd}, now, nil, "/dev/pts/3"); ok {
		t.Fatalf("captured %q while this pane's session is unwritten", id)
	}
	if id, ok := store.Capture(agentsession.Launch{Cwd: cwd}, now, nil, "/dev/pts/4"); !ok || id != secondID {
		t.Fatalf("second pane Capture = %q, %v", id, ok)
	}
	if got := writeSession(t, here, firstID, cwd, now, now.Add(3*time.Second)); got != firstFile {
		t.Fatalf("session file %q want %q", got, firstFile)
	}
	writeBreadcrumb(t, "/dev/pts/3", cwd, firstFile, false, now.Add(3*time.Second))
	if id, ok := store.Capture(agentsession.Launch{Cwd: cwd}, now, nil, "/dev/pts/3"); !ok || id != firstID {
		t.Fatalf("first pane Capture = %q, %v", id, ok)
	}
	if id, ok := store.Capture(agentsession.Launch{Cwd: cwd}, now, map[string]bool{firstID: true}, "/dev/pts/3"); ok {
		t.Fatalf("captured claimed %q", id)
	}
}

func TestOmpCaptureRefusesAStaleOrForeignBreadcrumb(t *testing.T) {
	store, root := freshStore(t)
	cwd := t.TempDir()
	now := time.Now().Truncate(time.Millisecond)
	const id = "01a0e200-0000-7000-8000-000000000006"
	file := writeSession(t, filepath.Join(root, "-project"), id, cwd, now, now)
	for _, tc := range []struct {
		name, tty, crumbCwd string
		modified            time.Time
	}{
		// a tty number the kernel handed to an earlier, finished pane,
		// even one that closed a moment before this launch
		{"left by an earlier pane", "/dev/pts/5", cwd, now.Add(-time.Hour)},
		{"left by a pane that just closed", "/dev/pts/5", cwd, now.Add(-2 * time.Second)},
		{"another directory", "/dev/pts/6", t.TempDir(), now},
	} {
		writeBreadcrumb(t, tc.tty, tc.crumbCwd, file, false, tc.modified)
		if got, ok := store.Capture(agentsession.Launch{Cwd: cwd}, now, nil, tc.tty); ok {
			t.Fatalf("%s: captured %q", tc.name, got)
		}
	}
	for _, tty := range []string{"", "pts/7", "/dev/pts/8"} {
		if got, ok := store.Capture(agentsession.Launch{Cwd: cwd}, now, nil, tty); ok {
			t.Fatalf("tty %q without a breadcrumb: captured %q", tty, got)
		}
	}
}

// A pane launched now can open a conversation from before the launch; its
// breadcrumb then names that older session, which is the one to bind.
func TestOmpCaptureAcceptsAnOlderSessionOpenedInThisLaunch(t *testing.T) {
	store, root := freshStore(t)
	cwd := t.TempDir()
	now := time.Now().Truncate(time.Millisecond)
	const id = "01a0e200-0000-7000-8000-000000000007"
	file := writeSession(t, filepath.Join(root, "-project"), id, cwd, now.Add(-24*time.Hour), now.Add(time.Second))
	writeBreadcrumb(t, "/dev/pts/10", cwd, file, false, now.Add(time.Second))
	if got, ok := store.Capture(agentsession.Launch{Cwd: cwd}, now, nil, "/dev/pts/10"); !ok || got != id {
		t.Fatalf("Capture = %q, %v", got, ok)
	}
}

func TestOmpCaptureResolvesSymlinkedCwd(t *testing.T) {
	store, root := freshStore(t)
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	now := time.Now().Truncate(time.Millisecond)
	const id = "01a0e200-0000-7000-8000-00000000000a"
	file := writeSession(t, filepath.Join(root, "-real"), id, agentsession.ResolvePath(real), now, now)
	writeBreadcrumb(t, "/dev/pts/9", agentsession.ResolvePath(real), file, false, now)
	if got, ok := store.Capture(agentsession.Launch{Cwd: link}, now, nil, "/dev/pts/9"); !ok || got != id {
		t.Fatalf("Capture via symlink = %q, %v", got, ok)
	}
}

func TestOmpSnapshotAndRecapture(t *testing.T) {
	store, root := freshStore(t)
	if root != filepath.Join(os.Getenv("PI_CODING_AGENT_DIR"), "sessions") {
		t.Fatalf("sessionsDir = %q", root)
	}
	cwd := t.TempDir()
	here := filepath.Join(root, "-project")
	now := time.Now().Truncate(time.Millisecond)
	const (
		oldID   = "01a0e200-0000-7000-8000-000000000001"
		otherID = "01a0e200-0000-7000-8000-000000000002"
		childID = "01a0e200-0000-7000-8000-000000000003"
		firstID = "01a0e200-0000-7000-8000-000000000004"
	)
	writeSession(t, here, oldID, cwd, now.Add(-time.Hour), now)
	writeSession(t, filepath.Join(root, "-elsewhere"), otherID, t.TempDir(), now, now)
	// a subagent log in a session's artifact directory shares the cwd
	writeSession(t, filepath.Join(here, "2026-09-27T09-44-11-661Z_"+oldID), childID, cwd, now, now)
	path := writeSession(t, here, firstID, cwd, now, now)
	snapshot, err := store.Snapshot(agentsession.Launch{Cwd: cwd})
	if err != nil || len(snapshot) != 2 {
		t.Fatalf("Snapshot = %v, %v", snapshot, err)
	}
	if id, ok := agentsession.Recapture(store, agentsession.Launch{Cwd: cwd}, snapshot, nil); ok {
		t.Fatalf("Recapture without new activity = %q", id)
	}
	later := now.Add(time.Minute)
	testenv.Must(t, os.Chtimes(path, later, later))
	if id, ok := agentsession.Recapture(store, agentsession.Launch{Cwd: cwd}, snapshot, nil); !ok || id != firstID {
		t.Fatalf("Recapture = %q, %v", id, ok)
	}
}

func TestOmpMetaSkipsMalformedHeaders(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"no-header":  `{"type":"title","v":1}` + "\n" + `{"type":"message"}` + "\n",
		"bad-id":     `{"type":"title","v":1}` + "\n" + `{"type":"session","id":"../x","timestamp":"2026-09-27T09:44:11.661Z","cwd":"/p"}` + "\n",
		"bad-stamp":  `{"type":"title","v":1}` + "\n" + `{"type":"session","id":"abc","timestamp":"yesterday","cwd":"/p"}` + "\n",
		"no-cwd":     `{"type":"title","v":1}` + "\n" + `{"type":"session","id":"abc","timestamp":"2026-09-27T09:44:11.661Z"}` + "\n",
		"not-json":   "garbage\nmore garbage\n",
		"empty-file": "",
	} {
		path := filepath.Join(dir, name+".jsonl")
		testenv.Must(t, os.WriteFile(path, []byte(body), 0o600))
		id, cwd, _, err := meta(path)
		if err != nil || id != "" || cwd != "" {
			t.Fatalf("%s: meta = %q, %q, %v", name, id, cwd, err)
		}
	}
	path := filepath.Join(dir, "header-first.jsonl")
	testenv.Must(t, os.WriteFile(path, []byte(`{"type":"session","id":"abc","timestamp":"2026-09-27T09:44:11.661Z","cwd":"/p"}`+"\n"), 0o600))
	if id, cwd, _, err := meta(path); err != nil || id != "abc" || cwd != "/p" {
		t.Fatalf("header on line 1: meta = %q, %q, %v", id, cwd, err)
	}
}

func TestOmpTranscriptPathAndTail(t *testing.T) {
	agentDir, cwd := t.TempDir(), t.TempDir()
	t.Setenv("PI_CODING_AGENT_SESSION_DIR", t.TempDir())
	t.Setenv("PI_CODING_AGENT_DIR", agentDir)
	encoded := strings.NewReplacer("/", "-", `\`, "-", ":", "-").Replace(strings.TrimLeft(agentsession.ResolvePath(cwd), `/\`))
	clitest.WantTranscript(t, CLI, cwd, "01a12b27-3455-75b7-80ac-db738fedb8b6", filepath.Join(agentDir, "sessions", "--"+encoded+"--"))
}

// omp files the steering it injects as user messages attributed to the
// agent, and marks synthetic ones; neither is a prompt anyone typed.
func TestOmpTranscriptTailSkipsAgentAuthoredUserMessages(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	lines := []string{
		`{"type":"message","message":{"role":"user","content":[{"type":"text","text":"typed prompt"}]}}`,
		`{"type":"message","message":{"role":"assistant","content":[{"type":"thinking","thinking":"hm"},{"type":"text","text":"the reply"}]}}`,
		`{"type":"message","message":{"role":"user","attribution":"agent","content":[{"type":"text","text":"steering"}]}}`,
		`{"type":"message","message":{"role":"user","synthetic":true,"content":[{"type":"text","text":"synthetic"}]}}`,
		`{"type":"custom","customType":"x","data":{}}`,
	}
	testenv.Must(t, os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644))
	prompt, reply, ok := transcriptTail(path, func(text string) string { return text })
	if !ok || prompt != "typed prompt" || reply != "the reply" {
		t.Fatalf("tail = %q / %q ok=%v", prompt, reply, ok)
	}
	if _, _, ok := transcriptTail(filepath.Join(t.TempDir(), "missing.jsonl"), func(text string) string { return text }); ok {
		t.Fatal("a missing file should not read ok")
	}
}
