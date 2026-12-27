//go:build !windows

package gemini

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/conversation"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

// The newest log record the agent's own processes wrote names its
// conversation. A gemini started from shell mode, in a process group of its
// own, logs to the same file and is skipped, as are metrics.
func TestGeminiReadsTheAgentsNewestConversationAndEmptiesTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "row.otel")
	shellMode := exec.Command("sleep", "60")
	shellMode.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	testenv.Must(t, shellMode.Start())
	t.Cleanup(func() {
		shellMode.Process.Kill()
		shellMode.Wait()
	})
	clitest.AppendFile(t, path, telemetryLog(os.Getpid(), "first")+telemetryLog(os.Getpid(), "cleared")+telemetryMetric+telemetryLog(shellMode.Process.Pid, "shell-mode"))
	var reader conversation.Reader
	id := ""
	if err := follow(&reader, path, func(current string) (bool, error) {
		id = current
		return true, nil
	}); err != nil || id != "cleared" {
		t.Fatalf("FollowTelemetry = %q, %v; want cleared", id, err)
	}
	if info, err := os.Stat(path); err != nil || info.Size() != 0 {
		t.Fatalf("telemetry after done = %v %v, want empty", info, err)
	}
	testenv.Must(t, follow(&reader, path, func(string) (bool, error) {
		t.Error("empty telemetry reported a conversation")
		return true, nil
	}))
}

// Windows refuses to remove a file another handle holds open, so a newer
// launch cannot replace the file under a reader there.
func TestTelemetryCleanupDoesNotTruncateANewerLaunchFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "row.otel")
	clitest.AppendFile(t, path, telemetryLog(os.Getpid(), "old"))
	newLaunch := telemetryLog(os.Getpid(), "new")
	reader := &conversation.Reader{}
	err := follow(reader, path, func(string) (bool, error) {
		if err := os.Remove(path); err != nil {
			return false, err
		}
		return true, os.WriteFile(path, []byte(newLaunch), 0o644)
	})
	testenv.Must(t, err)
	if data, err := os.ReadFile(path); err != nil || string(data) != newLaunch {
		t.Fatalf("new launch telemetry = %q, %v", data, err)
	}
}
