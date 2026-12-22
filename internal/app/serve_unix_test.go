//go:build unix

package app

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

// The detached process outlives the call, writes only to the log, and
// runs in a session of its own, so the shell that started it can hang up.
func TestStartDetachedLogsToAPrivateFileInANewSession(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), ServeLog)
	testenv.Must(t, os.WriteFile(logPath, []byte("earlier run\n"), 0o600))
	pid, err := startDetached("/bin/sh", []string{"-c", `read line; echo "stdin=[$line] pgid=$(ps -o pgid= -p $$ | tr -d ' ') pid=$$"; echo oops >&2`}, logPath)
	if err != nil {
		t.Fatalf("startDetached: %v", err)
	}
	if pid <= 0 {
		t.Fatalf("pid = %d", pid)
	}
	var log string
	testenv.WaitFor(5*time.Second, func() bool {
		raw, err := os.ReadFile(logPath)
		testenv.Must(t, err)
		log = string(raw)
		return strings.Contains(log, "oops")
	})
	if !strings.HasPrefix(log, "earlier run\n") {
		t.Fatalf("the log was not appended to: %q", log)
	}
	if !strings.Contains(log, "stdin=[] ") || !strings.Contains(log, "oops") {
		t.Fatalf("stdin or stderr went elsewhere: %q", log)
	}
	if want := "pid=" + strconv.Itoa(pid); !strings.Contains(log, want) {
		t.Fatalf("log %q does not come from pid %d", log, pid)
	}
	if !strings.Contains(log, "pgid="+strconv.Itoa(pid)+" ") {
		t.Fatalf("the process does not lead a session and process group of its own: %q", log)
	}
	info, err := os.Stat(logPath)
	testenv.Must(t, err)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("log mode = %v", info.Mode().Perm())
	}

	fresh := filepath.Join(t.TempDir(), ServeLog)
	if _, err := startDetached("/bin/sh", []string{"-c", "true"}, fresh); err != nil {
		t.Fatalf("startDetached: %v", err)
	}
	if info, err := os.Stat(fresh); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("a new log was created as %v (%v)", info.Mode().Perm(), err)
	}
}
