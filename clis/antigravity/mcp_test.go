package antigravity

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/YoanWai/agent-manager/internal/hooks"
	"github.com/YoanWai/agent-manager/internal/mcpreg"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

// agy leaves ${VAR} in a server's env unexpanded and hands the server its
// own environment instead, so the entry carries no env overlay.
func TestApplyAntigravityRegistersWithoutEnvOverlay(t *testing.T) {
	dir := testenv.FakeCLI(t, "agy", `if [ "$1" = "mcp" ] && [ "$2" = "add" ]; then
  printf '%s\n' "$@" > "$FAKE_AGY_ARGS"
  exit 0
fi
exit 1
`)
	argsPath := filepath.Join(dir, "args")
	exe := "/opt/bin/agent-manager"
	t.Setenv("FAKE_AGY_ARGS", argsPath)

	env := map[string]string{hooks.EnvSessionID: "sess-abcd"}
	command, err := mcpreg.Apply(addMCP, exe, dir, "agy", env)
	testenv.Must(t, err)
	if command != "agy" || env[hooks.EnvSessionID] != "sess-abcd" || len(env) != 1 {
		t.Fatalf("command = %q, env = %v", command, env)
	}
	args, err := os.ReadFile(argsPath)
	testenv.Must(t, err)
	if want := "mcp\nadd\nagent-manager\n--\n/opt/bin/agent-manager\nmcp\n"; string(args) != want {
		t.Fatalf("agy args = %q want %q", args, want)
	}
	marker, err := os.ReadFile(filepath.Join(dir, "mcp-antigravity-registered"))
	if err != nil || string(marker) != exe {
		t.Fatalf("marker = %q err=%v", marker, err)
	}
}
