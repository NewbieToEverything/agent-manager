package grok

import (
	"context"

	"github.com/YoanWai/agent-manager/internal/hooks"
	"github.com/YoanWai/agent-manager/internal/mcpreg"
)

// addMCP adds the server to grok's user-scope config once per binary path,
// via grok's own config writer.
func addMCP(ctx context.Context, exe, hooksDir, command string, _ map[string]string) (string, error) {
	add := mcpreg.Command{Name: "grok", Args: []string{"mcp", "add",
		"--scope", "user",
		"-e", hooks.EnvSessionID + "=${" + hooks.EnvSessionID + "}",
		mcpreg.ServerName, "--", exe, "mcp"}}
	return command, mcpreg.RegisterOnce(ctx, "grok", exe, hooksDir, add)
}
