package codex

import (
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/mcpreg"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestApplyCodexAppendsOverrides(t *testing.T) {
	env := map[string]string{}
	command, err := mcpreg.Apply(addMCP, "/opt/bin/agent-manager", t.TempDir(), "codex", env)
	testenv.Must(t, err)
	for _, want := range []string{
		`mcp_servers.agent-manager.command="/opt/bin/agent-manager"`,
		`mcp_servers.agent-manager.args=["mcp"]`,
		`mcp_servers.agent-manager.env_vars=["AGENT_MANAGER_SESSION_ID"]`,
	} {
		if !strings.Contains(command, want) {
			t.Fatalf("command %q missing %q", command, want)
		}
	}
}
