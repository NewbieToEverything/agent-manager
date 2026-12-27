package codex

import (
	"fmt"

	"github.com/YoanWai/agent-manager/internal/sessionreport"
	"github.com/YoanWai/agent-manager/internal/tmux"
)

func prepare(command string) (string, error) {
	// The shared server runs every session's MCP server and hooks under the environment of the session that started it.
	return command + " --no-daemon", nil
}

// addHooks adds session-scoped hooks for this launch only. Codex asks the
// user to review a hook it has not seen before and keeps their answer by the
// hook's content, so the handler is the same on every launch. SessionStart
// fires once a conversation is started or switched to, at its first prompt.
// Codex installed from npm runs a node launcher under the launched pid,
// which spawns the native binary that fires the hooks as its child in the
// same process group; the commands Codex runs get a group of their own.
func addHooks(target sessionreport.Target, command string, _ map[string]string) (string, error) {
	handler := fmt.Sprintf(`[{hooks=[{type="command",command=%q}]}]`, sessionreport.HookCommand(target, "session_id")+" "+sessionreport.SpawnedFlag)
	for _, event := range []string{"SessionStart", "UserPromptSubmit"} {
		command += " -c " + tmux.ShellQuote("hooks."+event+"="+handler)
	}
	return command, nil
}
