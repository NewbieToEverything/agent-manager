package commandcode

import (
	"context"

	"github.com/YoanWai/agent-manager/internal/mcpreg"
)

// Command Code overlays stored env onto process.env without expanding ${VAR}.
func addMCP(ctx context.Context, exe, hooksDir, command string, _ map[string]string) (string, error) {
	add := mcpreg.Command{Name: "cmd", Args: []string{"mcp", "add",
		"--scope", "user",
		mcpreg.ServerName, "--", exe, "mcp"}}
	return command, mcpreg.RegisterOnce(ctx, "command-code", exe, hooksDir, add)
}
