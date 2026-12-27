//go:build !windows

package codex

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/sessionreport"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

// The handler is the same text on every launch, which is what codex keeps
// the user's review of, and each -c value is TOML codex reads as a hook list.
// It reports with --spawned, since Codex from npm fires its hooks from the
// native binary its node launcher spawns below the launched pid.
func TestCodexAddsHooksForTheLaunchOnly(t *testing.T) {
	command, err := addHooks(clitest.Target(t), "codex resume abc", map[string]string{})
	testenv.Must(t, err)
	args, err := exec.Command("sh", "-c", `printarg() { for arg in "$@"; do printf '%s\0' "$arg"; done; }; printarg`+strings.TrimPrefix(command, "codex resume abc")).Output()
	if err != nil {
		t.Fatalf("unquote %q: %v", command, err)
	}
	words := strings.Split(strings.TrimSuffix(string(args), "\x00"), "\x00")
	if len(words) != 4 || words[0] != "-c" || words[2] != "-c" || !strings.HasPrefix(command, "codex resume abc -c ") {
		t.Fatalf("command = %q, want two -c values after the line", command)
	}
	for i, event := range []string{"SessionStart", "UserPromptSubmit"} {
		var parsed struct {
			Hooks map[string][]struct {
				Hooks []struct {
					Type    string `toml:"type"`
					Command string `toml:"command"`
				} `toml:"hooks"`
			} `toml:"hooks"`
		}
		if _, err := toml.Decode(words[2*i+1], &parsed); err != nil {
			t.Fatalf("-c %q: %v", words[2*i+1], err)
		}
		groups := parsed.Hooks[event]
		if len(groups) != 1 || len(groups[0].Hooks) != 1 || groups[0].Hooks[0].Type != "command" ||
			groups[0].Hooks[0].Command != sessionreport.HookCommand(clitest.Target(t), "session_id")+" --spawned" {
			t.Fatalf("-c %q = %+v, want our one handler for %s", words[2*i+1], parsed, event)
		}
	}
}
