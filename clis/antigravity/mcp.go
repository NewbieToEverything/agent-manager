package antigravity

import (
	"context"

	"github.com/YoanWai/agent-manager/internal/mcpreg"
)

// Antigravity passes a server its own environment and leaves ${VAR} in an
// env entry unexpanded, so the session id reaches the server by inheritance.
func addMCP(ctx context.Context, exe, hooksDir, command string, _ map[string]string) (string, error) {
	add := mcpreg.Command{Name: "agy", Args: []string{"mcp", "add", mcpreg.ServerName, "--", exe, "mcp"}}
	return command, mcpreg.RegisterOnce(ctx, "antigravity", exe, hooksDir, add)
}
