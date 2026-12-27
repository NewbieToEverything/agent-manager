// Package testenv holds test helpers shared across packages.
package testenv

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// SkipPOSIXShell skips a test whose fixture is a POSIX shell script, which
// Windows has no shell to run.
func SkipPOSIXShell(t testing.TB) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fixture is a POSIX shell script")
	}
}

// RequireGit skips a test when git is not installed.
func RequireGit(t testing.TB) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
}

// GitOutput runs git in dir and returns its trimmed output, failing the test
// when git fails.
func GitOutput(t testing.TB, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(string(out))
}

// RemoveIfNew removes dir when the test ends, unless it already existed:
// a path derived from a short hash can belong to a live process.
func RemoveIfNew(t testing.TB, dir string) {
	t.Helper()
	_, err := os.Lstat(dir)
	if err == nil {
		return
	}
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("check %s: %v", dir, err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Errorf("remove %s: %v", dir, err)
		}
	})
}

// IsolateGit unsets the variables that bind git to one repository, as a
// hook or `git rebase --exec` exports them. Inherited, they point every git
// command a test runs in a temp dir at the developer's own repo instead.
// git names the variables itself, so a release that adds one is covered.
func IsolateGit() error {
	out, err := exec.Command("git", "rev-parse", "--local-env-vars").Output()
	if errors.Is(err, exec.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("git rev-parse --local-env-vars: %w", err)
	}
	for _, key := range strings.Fields(string(out)) {
		os.Unsetenv(key)
	}
	return nil
}

// IsolateAgentHome points HOME at a fresh directory and unsets the variables
// that move a CLI's files elsewhere, so no test reads or writes the
// developer's own agent config. The returned cleanup removes the directory.
func IsolateAgentHome() (cleanup func(), err error) {
	home, err := os.MkdirTemp("", "agent-manager-home-")
	if err != nil {
		return nil, fmt.Errorf("test home: %w", err)
	}
	os.Setenv("HOME", home)
	os.Setenv("USERPROFILE", home)
	for _, key := range []string{
		"CLAUDE_CONFIG_DIR", "CODEX_HOME", "CURSOR_CONFIG_DIR", "GEMINI_CLI_HOME", "GROK_HOME",
		"HERMES_HOME", "OPENCODE_CONFIG", "OPENCODE_CONFIG_CONTENT", "OPENCODE_CONFIG_DIR",
		"PI_CODING_AGENT_DIR", "PI_CODING_AGENT_SESSION_DIR",
		"XDG_CONFIG_HOME", "XDG_DATA_HOME",
	} {
		os.Unsetenv(key)
	}
	return func() { os.RemoveAll(home) }, nil
}

// SetHome points os.UserHomeDir at dir: it reads HOME on Unix and
// USERPROFILE on Windows.
func SetHome(t testing.TB, dir string) {
	t.Helper()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
}

// WriteFile writes a file last written at modTime, making its directory.
func WriteFile(t testing.TB, path, content string, modTime time.Time) {
	t.Helper()
	Must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	Must(t, os.WriteFile(path, []byte(content), 0o644))
	Must(t, os.Chtimes(path, modTime, modTime))
}

// JSONString encodes s as a JSON string literal, so a Windows path's
// backslashes survive in a hand-built record.
func JSONString(s string) string {
	data, _ := json.Marshal(s)
	return string(data)
}

// FakeCLI puts an executable named name on PATH that runs script for every
// invocation, and returns a directory to use as the hooks directory.
func FakeCLI(t testing.TB, name, script string) string {
	t.Helper()
	SkipPOSIXShell(t)
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	Must(t, os.Mkdir(bin, 0o755))
	Must(t, os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script), 0o755))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

// Must fails the test at the caller's line when err is not nil.
func Must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// WaitFor calls done until it reports true or timeout passes, and reports
// whether it did. done runs on the caller's goroutine, so it may fail the test.
func WaitFor(timeout time.Duration, done func() bool) bool {
	deadline := time.Now().Add(timeout)
	for {
		if done() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(20 * time.Millisecond)
	}
}
