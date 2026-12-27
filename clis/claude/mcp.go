package claude

import (
	"context"
	"encoding/json"
	"path/filepath"

	"github.com/YoanWai/agent-manager/internal/atomicfile"
	"github.com/YoanWai/agent-manager/internal/hooks"
	"github.com/YoanWai/agent-manager/internal/mcpreg"
	"github.com/YoanWai/agent-manager/internal/tmux"
)

func mcpConfig(exe string) []byte {
	config := map[string]any{
		"mcpServers": map[string]any{
			mcpreg.ServerName: map[string]any{
				"command": exe,
				"args":    []string{"mcp"},
				"env": map[string]string{
					hooks.EnvSessionID: "${" + hooks.EnvSessionID + "}",
				},
			},
		},
	}
	data, _ := json.MarshalIndent(config, "", "  ")
	return data
}

func addMCP(_ context.Context, exe, hooksDir, command string, _ map[string]string) (string, error) {
	path := filepath.Join(hooksDir, "mcp-claude.json")
	if err := atomicfile.WriteIfChanged(path, mcpConfig(exe), 0o644); err != nil {
		return "", err
	}
	return command + " --mcp-config " + tmux.ShellQuote(path), nil
}
