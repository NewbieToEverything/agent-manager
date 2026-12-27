package commandcode

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/hooks"
	"github.com/YoanWai/agent-manager/internal/mcpreg"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestApplyCommandCodeSkipsWhenMarkerMatches(t *testing.T) {
	dir := t.TempDir()
	testenv.Must(t, os.WriteFile(filepath.Join(dir, "mcp-command-code-registered"), []byte("/opt/bin/agent-manager"), 0o644))
	env := map[string]string{hooks.EnvSessionID: "sess-abcd"}
	command, err := mcpreg.Apply(addMCP, "/opt/bin/agent-manager", dir, "cmd", env)
	testenv.Must(t, err)
	if command != "cmd" {
		t.Fatalf("command = %q", command)
	}
	if env[hooks.EnvSessionID] != "sess-abcd" {
		t.Fatalf("env = %v, want the per-session id left on the launch environment", env)
	}
}

func TestApplyCommandCodeRegistersWithoutEnvOverlay(t *testing.T) {
	dir := testenv.FakeCLI(t, "cmd", `if [ "$1" = "mcp" ] && [ "$2" = "add" ]; then
  printf '%s\n' "$@" > "$FAKE_CMD_ARGS"
  exit 0
fi
exit 1
`)
	argsPath := filepath.Join(dir, "args")
	exe := "/opt/bin/agent-manager"
	t.Setenv("FAKE_CMD_ARGS", argsPath)
	t.Setenv(hooks.EnvSessionID, "parent-session")

	env := map[string]string{hooks.EnvSessionID: "sess-abcd"}
	command, err := mcpreg.Apply(addMCP, exe, dir, "cmd", env)
	testenv.Must(t, err)
	if command != "cmd" {
		t.Fatalf("command = %q", command)
	}
	if env[hooks.EnvSessionID] != "sess-abcd" || len(env) != 1 {
		t.Fatalf("env = %v, want the per-session id left on the launch environment", env)
	}
	args, err := os.ReadFile(argsPath)
	testenv.Must(t, err)
	wantArgs := "mcp\nadd\n--scope\nuser\nagent-manager\n--\n/opt/bin/agent-manager\nmcp\n"
	if string(args) != wantArgs {
		t.Fatalf("cmd args = %q want %q", args, wantArgs)
	}
	if strings.Contains(string(args), hooks.EnvSessionID) || strings.Contains(string(args), "parent-session") {
		t.Fatalf("cmd mcp add overlaid an env placeholder: %q", args)
	}
	marker, err := os.ReadFile(filepath.Join(dir, "mcp-command-code-registered"))
	if err != nil || string(marker) != exe {
		t.Fatalf("marker = %q err=%v", marker, err)
	}
}
