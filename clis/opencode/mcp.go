package opencode

import (
	"context"
	"encoding/json"
	"path/filepath"

	"github.com/YoanWai/agent-manager/internal/atomicfile"
	"github.com/YoanWai/agent-manager/internal/hooks"
	"github.com/YoanWai/agent-manager/internal/mcpreg"
	"github.com/YoanWai/agent-manager/internal/tmux"
)

const (
	configFileVar    = "OPENCODE_CONFIG"
	configContentVar = "OPENCODE_CONFIG_CONTENT"
)

func mcpConfig(exe string) []byte {
	config := map[string]any{
		"$schema": "https://opencode.ai/config.json",
		"mcp": map[string]any{
			mcpreg.ServerName: map[string]any{
				"type":    "local",
				"command": []string{exe, "mcp"},
				"enabled": true,
				"environment": map[string]string{
					hooks.EnvSessionID: "{env:" + hooks.EnvSessionID + "}",
				},
			},
		},
	}
	data, _ := json.MarshalIndent(config, "", "  ")
	return data
}

func addMCP(_ context.Context, exe, hooksDir, command string, env map[string]string) (string, error) {
	tmux.CarryUserEnv(env, configFileVar)
	tmux.CarryUserEnv(env, configContentVar)
	// OPENCODE_CONFIG names a single file. A user who has theirs there keeps
	// it, and the server joins the config OpenCode merges over it, where an
	// entry of theirs with its name can still switch it off.
	if env[configFileVar] != "" {
		if err := mcpreg.MergeConfigUnder(env, configContentVar, mcpConfig(exe)); err != nil {
			return "", err
		}
		return command, nil
	}
	path := filepath.Join(hooksDir, "mcp-opencode.json")
	if err := atomicfile.WriteIfChanged(path, mcpConfig(exe), 0o644); err != nil {
		return "", err
	}
	env[configFileVar] = path
	return command, nil
}
