package copilot

import (
	"encoding/json"
	"path/filepath"

	"github.com/YoanWai/agent-manager/internal/atomicfile"
	"github.com/YoanWai/agent-manager/internal/sessionreport"
	"github.com/YoanWai/agent-manager/internal/tmux"
)

// addPlugin loads a plugin of the manager's own for this launch only,
// beside the plugins the user installed. sessionStart fires at the first
// prompt of a new conversation; a /fork or /resume fires nothing, so the
// next prompt names the conversation the agent switched to.
func addPlugin(target sessionreport.Target, command string, _ map[string]string) (string, error) {
	dir := filepath.Join(target.HooksDir, "agent-manager-copilot")
	manifest, _ := json.Marshal(map[string]string{"name": "agent-manager", "description": "Reports the conversation this session is on to Agent Manager.", "version": "1.0.0"})
	if err := atomicfile.WriteIfChanged(filepath.Join(dir, "plugin.json"), manifest, 0o644); err != nil {
		return "", err
	}
	// A subagent fires the same hooks under its own id, with an agentId the
	// main agent's input never carries.
	handler := []map[string]any{{"type": "command", "bash": sessionreport.HookCommand(target, "sessionId") + " --unless agentId", "timeoutSec": 10}}
	config, _ := json.MarshalIndent(map[string]any{"version": 1, "hooks": map[string]any{"sessionStart": handler, "userPromptSubmitted": handler}}, "", "  ")
	if err := atomicfile.WriteIfChanged(filepath.Join(dir, "hooks", "hooks.json"), config, 0o644); err != nil {
		return "", err
	}
	return command + " --plugin-dir " + tmux.ShellQuote(dir), nil
}
