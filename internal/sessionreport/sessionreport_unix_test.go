//go:build !windows

// A Windows launch wires no conversation report (see launch's
// tracksConversations), so nothing there reaches this package.

package sessionreport

import (
	"testing"

	"github.com/YoanWai/agent-manager/internal/tmux"
)

const oddExe = `/opt/a b/it's "here"/agent-manager`

func TestHookCommandQuotesTheBinary(t *testing.T) {
	got := HookCommand(Target{CLI: "codex", Exe: oddExe}, "session_id")
	if want := "exec " + tmux.ShellQuote(oddExe) + " track-conversation --tool codex --key session_id"; got != want {
		t.Fatalf("HookCommand = %q, want %q", got, want)
	}
}
