//go:build !windows

package antigravity

import (
	"path/filepath"
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/conversation"
)

// fileURISpelling is the path part agy writes in a file URI: a POSIX
// directory's own absolute path.
func fileURISpelling(dir string) string {
	return dir
}

// Windows has no /proc, so no process's open files are listed there.
// Antigravity holds its conversation's presence lock open, so the one such
// file the agent holds names its conversation.
func TestHeldConversationNamesTheOneFileTheAgentHolds(t *testing.T) {
	root := t.TempDir()
	clitest.HoldOpen(t, filepath.Join(root, "muse", "sessions", "01a1183b-cbc5.json"))
	clitest.HoldOpen(t, filepath.Join(root, "antigravity-cli", "presence", "93f26d7d-480a.lock"))
	clitest.HoldOpen(t, filepath.Join(root, "antigravity-cli", "conversations", "70b8e342.db"))
	id, err := current(conversation.Following{Agent: clitest.RecordedNow()})
	if want := "93f26d7d-480a"; err != nil || id != want {
		t.Fatalf("antigravity = %q, %v; want %q", id, err, want)
	}
}
