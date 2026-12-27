package gemini

import (
	"context"

	"github.com/YoanWai/agent-manager/internal/hooks"
	"github.com/YoanWai/agent-manager/internal/mcpreg"
)

// addMCP adds the server to gemini's user-scope settings.json once per binary
// path, via gemini's own config writer. Gemini expands ${VAR} in a server's
// env block at launch, so the entry forwards the per-session id env var.
func addMCP(ctx context.Context, exe, hooksDir, command string, _ map[string]string) (string, error) {
	add := mcpreg.Command{Name: "gemini", Args: []string{"mcp", "add",
		"--scope", "user",
		"-e", hooks.EnvSessionID + "=${" + hooks.EnvSessionID + "}",
		mcpreg.ServerName, exe, "mcp"}}
	return command, mcpreg.RegisterOnce(ctx, "gemini", exe, hooksDir, add)
}
