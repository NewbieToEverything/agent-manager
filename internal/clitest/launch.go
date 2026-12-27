package clitest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/sessionreport"
	"github.com/YoanWai/agent-manager/internal/testenv"
	"github.com/YoanWai/agent-manager/internal/tmux"
)

// WantGenerated fails the test unless the file at path holds each of parts.
func WantGenerated(t testing.TB, path string, parts ...string) {
	t.Helper()
	source, err := os.ReadFile(path)
	testenv.Must(t, err)
	for _, part := range parts {
		if !strings.Contains(string(source), part) {
			t.Fatalf("%s lacks %s:\n%s", filepath.Base(path), part, source)
		}
	}
}

// WantExtension fails the test unless report loads an extension from the
// file name, beside the user's own, reporting on events with flags.
func WantExtension(t *testing.T, report func(target sessionreport.Target, command string, env map[string]string) (string, error), name, events, flags string) {
	t.Helper()
	target := Target(t)
	command, err := report(target, "agent --session 'abc' -e mine.ts", map[string]string{})
	testenv.Must(t, err)
	path := filepath.Join(target.HooksDir, name)
	if want := "agent --session 'abc' -e mine.ts -e " + tmux.ShellQuote(path); command != want {
		t.Fatalf("command = %q, want %q", command, want)
	}
	WantGenerated(t, path, events, testenv.JSONString(OddExe), flags, "ctx.sessionManager.getSessionId()", "if (!ctx.hasUI) return;")
}
