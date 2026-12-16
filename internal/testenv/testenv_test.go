package testenv

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestIsolateGit(t *testing.T) {
	RequireGit(t)
	bound := map[string]string{
		"GIT_DIR":        "/elsewhere/.git",
		"GIT_WORK_TREE":  "/elsewhere",
		"GIT_INDEX_FILE": "/elsewhere/.git/index",
		"GIT_COMMON_DIR": "/elsewhere/.git",
	}
	for key, value := range bound {
		t.Setenv(key, value)
	}
	t.Setenv("GIT_EDITOR", "true")
	if err := IsolateGit(); err != nil {
		t.Fatal(err)
	}
	left := map[string]string{}
	for _, key := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_EDITOR"} {
		if value, ok := os.LookupEnv(key); ok {
			left[key] = value
		}
	}
	if want := map[string]string{"GIT_EDITOR": "true"}; !maps.Equal(left, want) {
		t.Fatalf("environment after IsolateGit = %v, want %v", left, want)
	}
}

func TestIsolateGitReportsAFailedGit(t *testing.T) {
	SkipPOSIXShell(t)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	err := IsolateGit()
	if want := "git rev-parse --local-env-vars: exit status 3"; err == nil || err.Error() != want {
		t.Fatalf("IsolateGit() = %v, want %s", err, want)
	}
}

func TestIsolateGitWithoutGit(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("GIT_DIR", "/elsewhere/.git")
	if err := IsolateGit(); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("GIT_DIR"); got != "/elsewhere/.git" {
		t.Fatalf("GIT_DIR = %q, want it left alone", got)
	}
}

func TestIsolateAgentHome(t *testing.T) {
	developer := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "CLAUDE_CONFIG_DIR", "GROK_HOME"} {
		t.Setenv(key, developer)
	}
	cleanup, err := IsolateAgentHome()
	Must(t, err)
	home, err := os.UserHomeDir()
	Must(t, err)
	if home == developer || os.Getenv("CLAUDE_CONFIG_DIR") != "" || os.Getenv("GROK_HOME") != "" {
		t.Fatalf("home %q, CLAUDE_CONFIG_DIR %q, GROK_HOME %q still reach the developer's config", home, os.Getenv("CLAUDE_CONFIG_DIR"), os.Getenv("GROK_HOME"))
	}
	cleanup()
	if _, err := os.Stat(home); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("cleanup left %s behind: %v", home, err)
	}
}

func TestWaitForReportsWhenDoneTurnsTrue(t *testing.T) {
	calls := 0
	if !WaitFor(time.Second, func() bool { calls++; return calls == 3 }) {
		t.Fatal("WaitFor gave up before done reported true")
	}
	if calls != 3 {
		t.Fatalf("done ran %d times, want 3", calls)
	}
}

func TestWaitForGivesUpAfterTheTimeout(t *testing.T) {
	start := time.Now()
	if WaitFor(50*time.Millisecond, func() bool { return false }) {
		t.Fatal("WaitFor reported a condition that never held")
	}
	if waited := time.Since(start); waited < 50*time.Millisecond {
		t.Fatalf("WaitFor gave up after %v, before its timeout", waited)
	}
}

func TestRemoveIfNewKeepsADirectoryThatAlreadyExisted(t *testing.T) {
	existing := t.TempDir()
	created := filepath.Join(t.TempDir(), "created")
	t.Run("register", func(t *testing.T) {
		RemoveIfNew(t, existing)
		RemoveIfNew(t, created)
		Must(t, os.Mkdir(created, 0o700))
	})
	if _, err := os.Stat(existing); err != nil {
		t.Fatalf("a directory that existed before was removed: %v", err)
	}
	if _, err := os.Stat(created); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a directory the test created was left behind: %v", err)
	}
}

type recordingTB struct {
	testing.TB
	failures []string
	cleanups []func()
}

func (r *recordingTB) Helper() {}

func (r *recordingTB) Fatalf(format string, args ...any) {
	r.failures = append(r.failures, fmt.Sprintf(format, args...))
	runtime.Goexit()
}

func (r *recordingTB) Errorf(format string, args ...any) {
	r.failures = append(r.failures, fmt.Sprintf(format, args...))
}

func (r *recordingTB) Cleanup(cleanup func()) { r.cleanups = append(r.cleanups, cleanup) }

func runRecording(t *testing.T, call func(tb *recordingTB)) *recordingTB {
	t.Helper()
	tb := &recordingTB{TB: t}
	done := make(chan struct{})
	go func() {
		defer close(done)
		call(tb)
	}()
	<-done
	return tb
}

func TestRemoveIfNewFailsWhenItCannotCheckThePath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows reports a path below a file as missing")
	}
	file := filepath.Join(t.TempDir(), "file")
	Must(t, os.WriteFile(file, nil, 0o600))
	tb := runRecording(t, func(tb *recordingTB) { RemoveIfNew(tb, filepath.Join(file, "child")) })
	if len(tb.failures) != 1 || len(tb.cleanups) != 0 {
		t.Fatalf("failures %q, cleanups %d, want one failure and no cleanup", tb.failures, len(tb.cleanups))
	}
}

func TestRemoveIfNewReportsAFailedRemoval(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows ignores directory write permission")
	}
	if os.Geteuid() == 0 {
		t.Skip("root removes any directory regardless of mode")
	}
	parent := t.TempDir()
	dir := filepath.Join(parent, "control")
	tb := runRecording(t, func(tb *recordingTB) { RemoveIfNew(tb, dir) })
	Must(t, os.Mkdir(dir, 0o700))
	Must(t, os.WriteFile(filepath.Join(dir, "socket"), nil, 0o600))
	Must(t, os.Chmod(parent, 0o500))
	t.Cleanup(func() { os.Chmod(parent, 0o700) })
	for _, cleanup := range tb.cleanups {
		cleanup()
	}
	if len(tb.failures) != 1 {
		t.Fatalf("failures %q, want the failed removal reported", tb.failures)
	}
}
