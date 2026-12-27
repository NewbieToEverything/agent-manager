package kiro

import (
	"context"

	"github.com/YoanWai/agent-manager/internal/hooks"
	"github.com/YoanWai/agent-manager/internal/mcpreg"
)

// Kiro expands ${VAR} in a server's env block when it starts the server.
// A plain add exits 1 on an existing entry, so --force replaces the one an
// earlier binary path registered.
func addMCP(ctx context.Context, exe, hooksDir, command string, _ map[string]string) (string, error) {
	add := mcpreg.Command{Name: "kiro-cli", Args: []string{"mcp", "add",
		"--scope", "global",
		"--name", mcpreg.ServerName,
		"--command", exe,
		"--args", "mcp",
		"--env", hooks.EnvSessionID + "=${" + hooks.EnvSessionID + "}",
		"--force"}}
	return command, mcpreg.RegisterOnce(ctx, "kiro", exe, hooksDir, add)
}
