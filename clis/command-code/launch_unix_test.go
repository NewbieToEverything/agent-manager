//go:build !windows

package commandcode

import (
	"path/filepath"
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/testenv"
	"github.com/YoanWai/agent-manager/internal/tmux"
)

func TestCommandCodeLoadsAModForTheSession(t *testing.T) {
	target := clitest.Target(t)
	command, err := addMod(target, "cmd --session abc --mod mine.ts", map[string]string{})
	testenv.Must(t, err)
	path := filepath.Join(target.HooksDir, "agent-manager-command-code.ts")
	if want := "cmd --session abc --mod mine.ts --mod " + tmux.ShellQuote(path); command != want {
		t.Fatalf("command = %q, want %q", command, want)
	}
	clitest.WantGenerated(t, path, testenv.JSONString(clitest.OddExe), `"--tool", "acme", "--spawned"`, "onSessionStart", "info.sessionId")
}
