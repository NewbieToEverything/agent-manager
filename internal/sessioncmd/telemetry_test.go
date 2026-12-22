package sessioncmd

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/hooks"
	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/store"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func geminiRecord(pid int, conversation string) string {
	return fmt.Sprintf(`{
  "hrTime": [1791409522, 876000000],
  "resource": {"_rawAttributes": [["process.pid", %d]]},
  "attributes": {"session.id": %q, "event.name": "gemini_cli.user_prompt"}
}
`, pid, conversation)
}

// The follower records what gemini last logged and empties the file while
// the agent runs, and reads once more after it quits, so a switch logged
// just before the agent ended still moves the row.
func TestFollowTelemetryRecordsAndEmptiesUntilTheAgentQuits(t *testing.T) {
	_, st := conversationStore(t)
	testenv.Must(t, st.CreateSession(store.Session{ID: "gem12345", Name: "gem12345", Tool: "gemini", Cwd: t.TempDir(), Status: status.Idle}))
	file := filepath.Join(t.TempDir(), "gem12345.otel")
	testenv.Must(t, os.WriteFile(file, []byte(geminiRecord(os.Getpid(), "started-one")), 0o644))
	polls := 0
	alive := func(int) bool {
		polls++
		switch polls {
		case 1:
			return true
		case 2:
			if got := storedConversation(t, st, "gem12345"); got != "started-one" {
				t.Errorf("after the first poll the row is on %q", got)
			}
			if info, err := os.Stat(file); err != nil || info.Size() != 0 {
				t.Errorf("telemetry after the first poll = %v %v, want empty", info, err)
			}
			if err := os.WriteFile(file, []byte(geminiRecord(os.Getpid(), "cleared-two")), 0o644); err != nil {
				t.Error(err)
			}
		}
		return false
	}
	testenv.Must(t, followTelemetry(st, "gem12345", file, 0, os.Getpid(), time.Millisecond, alive))
	if polls != 2 {
		t.Fatalf("polled %d times, want one while running and a last one after", polls)
	}
	if got := storedConversation(t, st, "gem12345"); got != "cleared-two" {
		t.Fatalf("after the agent quit the row is on %q, want the last logged conversation", got)
	}
}

func TestAnOlderTelemetryFollowerLeavesTheRelaunchFileAlone(t *testing.T) {
	_, st := conversationStore(t)
	const row = "gem12345"
	testenv.Must(t, st.CreateSession(store.Session{ID: row, Name: "gemini", Tool: "gemini", Cwd: t.TempDir(), Status: status.Idle}))
	launchedAt := time.Now()
	testenv.Must(t, st.SetAgentLaunchedAt(row, launchedAt))
	manager := hooks.NewManager(t.TempDir())
	testenv.Must(t, os.MkdirAll(manager.Dir(), 0o755))
	oldFile := manager.TelemetryFile(row, 0)
	newFile := manager.TelemetryFile(row, store.LaunchStamp(launchedAt))
	newRecord := geminiRecord(os.Getpid(), "new-conversation")
	testenv.Must(t, os.WriteFile(oldFile, []byte(geminiRecord(os.Getpid(), "old-conversation")), 0o644))
	testenv.Must(t, os.WriteFile(newFile, []byte(newRecord), 0o644))
	ended := func(int) bool { return false }
	testenv.Must(t, followTelemetry(st, row, oldFile, 0, os.Getpid(), time.Millisecond, ended))
	if data, err := os.ReadFile(newFile); err != nil || string(data) != newRecord {
		t.Fatalf("old follower consumed the relaunch's telemetry: %q, %v", data, err)
	}
	if got := storedConversation(t, st, row); got != "" {
		t.Fatalf("old follower moved the relaunched row to %q", got)
	}
	testenv.Must(t, followTelemetry(st, row, newFile, store.LaunchStamp(launchedAt), os.Getpid(), time.Millisecond, ended))
	if got := storedConversation(t, st, row); got != "new-conversation" {
		t.Fatalf("new follower reported %q", got)
	}
}
