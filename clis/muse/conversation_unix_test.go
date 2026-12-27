//go:build !windows

package muse

import (
	"path/filepath"
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/conversation"
)

// Windows has no /proc, so no process's open files are listed there.
// Muse holds its current session's registry file or session lock open, so
// the one such file the agent holds names its conversation.
func TestHeldConversationNamesTheOneFileTheAgentHolds(t *testing.T) {
	root := t.TempDir()
	clitest.HoldOpen(t, filepath.Join(root, "muse", "sessions", "01a1183b-cbc5.json"))
	clitest.HoldOpen(t, filepath.Join(root, "antigravity-cli", "presence", "93f26d7d-480a.lock"))
	clitest.HoldOpen(t, filepath.Join(root, "antigravity-cli", "conversations", "70b8e342.db"))
	id, err := current(conversation.Following{Agent: clitest.RecordedNow()})
	if want := "01a1183b-cbc5"; err != nil || id != want {
		t.Fatalf("muse = %q, %v; want %q", id, err, want)
	}

	second := clitest.HoldOpen(t, filepath.Join(root, "muse", "sessions", "01a1183b-4d90.json"))
	if id, err := current(conversation.Following{Agent: clitest.RecordedNow()}); err != nil || id != "" {
		t.Fatalf("two held sessions = %q, %v; want none named", id, err)
	}
	second.Close()
	if id, err := current(conversation.Following{Agent: clitest.RecordedNow()}); err != nil || id != "01a1183b-cbc5" {
		t.Fatalf("after closing one = %q, %v", id, err)
	}
	clitest.HoldOpen(t, filepath.Join(root, "share", "muse", "sessions", "2026", "10", "08", "01a1183b-cbc5", ".session.lock"))
	if id, err := current(conversation.Following{Agent: clitest.RecordedNow()}); err != nil || id != "01a1183b-cbc5" {
		t.Fatalf("registry entry and session lock of one session = %q, %v", id, err)
	}
}

func TestHeldConversationReadsMusesSessionLock(t *testing.T) {
	clitest.HoldOpen(t, filepath.Join(t.TempDir(), "muse", "sessions", "2026", "10", "08", "01a11886-aac3", ".session.lock"))
	if id, err := current(conversation.Following{Agent: clitest.RecordedNow()}); err != nil || id != "01a11886-aac3" {
		t.Fatalf("session lock = %q, %v", id, err)
	}
}
