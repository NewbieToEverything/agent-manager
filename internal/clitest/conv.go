package clitest

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/agentsession"
	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/conversation"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func Load(t testing.TB, load func() (config.CLI, error)) config.CLI {
	t.Helper()
	cli, err := load()
	testenv.Must(t, err)
	return cli
}

func CheckFileStore(t *testing.T, fresh func(*testing.T) (agentsession.Store, string), write func(t *testing.T, root, cwd, id string, at time.Time) string) {
	t.Run("SnapshotsDistinguishEmptyFromUnavailable", func(t *testing.T) {
		store, root := fresh(t)
		got, err := store.Snapshot(agentsession.Launch{Cwd: t.TempDir()})
		if err == nil || got != nil {
			t.Fatalf("unavailable store snapshot = %v, %v; want nil and an error", got, err)
		}
		testenv.Must(t, os.MkdirAll(root, 0o755))
		got, err = store.Snapshot(agentsession.Launch{Cwd: t.TempDir()})
		if err != nil || got == nil || len(got) != 0 {
			t.Fatalf("empty store snapshot = %v, %v; want non-nil empty", got, err)
		}
	})

	// A conversation the scan cannot open may be the one a relaunch picks, and a
	// snapshot that left it out would let recapture bind it as new.
	t.Run("RefuseAnUnreadableConversation", func(t *testing.T) {
		store, root := fresh(t)
		cwd, launch := t.TempDir(), time.Now()
		unreadable := write(t, root, cwd, "unreadable", launch)
		write(t, root, cwd, "readable", launch.Add(time.Second))
		if snapshot, err := store.Snapshot(agentsession.Launch{Cwd: cwd}); err != nil || len(snapshot) != 2 {
			t.Fatalf("readable snapshot = %v, %v; want both conversations", snapshot, err)
		}
		if runtime.GOOS == "windows" {
			t.Skip("chmod cannot deny reads on Windows")
		}
		testenv.Must(t, os.Chmod(unreadable, 0))
		if snapshot, err := store.Snapshot(agentsession.Launch{Cwd: cwd}); err == nil {
			t.Fatalf("snapshot = %v past an unreadable conversation; want unavailable", snapshot)
		}
		if id, ok := store.Capture(agentsession.Launch{Cwd: cwd}, launch, map[string]bool{}, ""); ok {
			t.Fatalf("captured %q past an unreadable conversation", id)
		}
	})

	// An oversized line is a record the scan cannot parse, not a store it cannot
	// read, so the store still snapshots.
	t.Run("SkipAnOversizedRecord", func(t *testing.T) {
		store, root := fresh(t)
		cwd := t.TempDir()
		path := write(t, root, cwd, "first", time.Now())
		oversized := strings.Repeat("x", 1024*1024+1) + "\n"
		testenv.Must(t, os.WriteFile(path, []byte(oversized), 0o644))
		if snapshot, err := store.Snapshot(agentsession.Launch{Cwd: cwd}); err != nil || len(snapshot) != 0 {
			t.Fatalf("snapshot = %v, %v; want empty", snapshot, err)
		}
	})
}

func WantSavedOnlyThere(t *testing.T, load func() (config.CLI, error), name, id string, launch agentsession.Launch) {
	t.Helper()
	cli := Load(t, load)
	elsewhere := launch
	elsewhere.Cwd = agentsession.ResolvePath(t.TempDir())
	if saved, err := cli.HasSaved(name, id, launch); err != nil || !saved {
		t.Errorf("%s in its own directory = %v %v, want saved", id, saved, err)
	}
	if saved, err := cli.HasSaved(name, id, elsewhere); err != nil || saved {
		t.Errorf("%s in another directory = %v %v, want not saved", id, saved, err)
	}
	if saved, err := cli.HasSaved(name, "conv-missing", launch); err != nil || saved {
		t.Errorf("a missing %s conversation = %v %v, want not saved", name, saved, err)
	}
	if saved, _ := cli.HasSaved(name, id, agentsession.Launch{Cwd: launch.Cwd}); saved {
		t.Errorf("%s found without the launch environment that points at its store", id)
	}
}

func WantTranscript(t *testing.T, load func() (config.CLI, error), cwd, id, dir string) {
	t.Helper()
	// pi 1.1.0 and omp 18.8.8 session files, captured after two prompts typed
	// into each pane. The pi system message carries its sections of the
	// system prompt in the live file; the fixture keeps the record without
	// them, since its content is empty and it is stepped over either way.
	names, err := filepath.Glob(filepath.Join("testdata", "conversations", "*.jsonl"))
	if err != nil || len(names) != 1 {
		t.Fatalf("fixture: %v %v", names, err)
	}
	data, err := os.ReadFile(names[0])
	testenv.Must(t, err)
	want := filepath.Join(dir, filepath.Base(names[0]))
	testenv.WriteFile(t, want, string(data), time.Now())

	transcript := Load(t, load).Transcript
	path, err := transcript.Path(agentsession.Launch{Cwd: cwd}, id)
	if err != nil || path != want {
		t.Fatalf("path = %q err=%v, want %q", path, err, want)
	}
	if _, err := transcript.Path(agentsession.Launch{Cwd: cwd}, "other-id"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a session the directory holds no file for: err=%v, want ErrNotExist", err)
	}
	if _, err := transcript.Path(agentsession.Launch{Cwd: t.TempDir()}, id); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a directory the tool never ran in: err=%v, want ErrNotExist", err)
	}
	prompt, reply, ok := transcript.Tail(path, func(text string) string { return text })
	if !ok || prompt != "Now reply with exactly the word YES." || reply != "YES" {
		t.Fatalf("tail = %q / %q ok=%v", prompt, reply, ok)
	}
	skipNewest := func(text string) string {
		if strings.HasPrefix(text, "Now reply") {
			return ""
		}
		return text
	}
	if prompt, _, _ := transcript.Tail(path, skipNewest); prompt != "Reply with exactly the word OK." {
		t.Fatalf("prompt = %q, want the newest kept user text", prompt)
	}
}

func AppendFile(t *testing.T, path, content string) {
	t.Helper()
	testenv.Must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	testenv.Must(t, err)
	defer file.Close()
	if _, err := file.WriteString(content); err != nil {
		t.Fatal(err)
	}
}

func HoldOpen(t *testing.T, path string) *os.File {
	t.Helper()
	testenv.Must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	file, err := os.Create(path)
	testenv.Must(t, err)
	t.Cleanup(func() { file.Close() })
	return file
}

// RecordedNow is this test process standing in for an agent whose launch
// recorded it just now.
func RecordedNow() conversation.Agent {
	return conversation.Agent{PID: os.Getpid(), Recorded: time.Now()}
}
