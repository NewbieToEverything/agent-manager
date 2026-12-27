package copilot

import (
	"context"
	"encoding/json"
	"path/filepath"

	"github.com/YoanWai/agent-manager/internal/atomicfile"
	"github.com/YoanWai/agent-manager/internal/mcpreg"
	"github.com/YoanWai/agent-manager/internal/tmux"
)

// Copilot starts a local server with the session's environment, so the
// server finds its session id there.
func mcpConfig(exe string) []byte {
	config := map[string]any{
		"mcpServers": map[string]any{
			mcpreg.ServerName: map[string]any{
				"type":    "local",
				"command": exe,
				"args":    []string{"mcp"},
			},
		},
	}
	data, _ := json.MarshalIndent(config, "", "  ")
	return data
}

func addMCP(_ context.Context, exe, hooksDir, command string, _ map[string]string) (string, error) {
	path := filepath.Join(hooksDir, "mcp-copilot.json")
	if err := atomicfile.WriteIfChanged(path, mcpConfig(exe), 0o644); err != nil {
		return "", err
	}
	return command + " --additional-mcp-config " + tmux.ShellQuote("@"+path), nil
}
