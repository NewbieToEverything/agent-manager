package codex

import (
	"context"
	"fmt"

	"github.com/YoanWai/agent-manager/internal/hooks"
	"github.com/YoanWai/agent-manager/internal/mcpreg"
	"github.com/YoanWai/agent-manager/internal/tmux"
)

func addMCP(_ context.Context, exe, _, command string, _ map[string]string) (string, error) {
	overrides := []string{
		fmt.Sprintf(`mcp_servers.%s.command=%q`, mcpreg.ServerName, exe),
		fmt.Sprintf(`mcp_servers.%s.args=["mcp"]`, mcpreg.ServerName),
		fmt.Sprintf(`mcp_servers.%s.env_vars=[%q]`, mcpreg.ServerName, hooks.EnvSessionID),
	}
	for _, override := range overrides {
		command += " -c " + tmux.ShellQuote(override)
	}
	return command, nil
}
