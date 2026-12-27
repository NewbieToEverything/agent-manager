package commandcode

import (
	_ "embed"
	"path/filepath"

	"github.com/YoanWai/agent-manager/internal/atomicfile"
	"github.com/YoanWai/agent-manager/internal/sessionreport"
	"github.com/YoanWai/agent-manager/internal/tmux"
)

//go:embed mod.ts
var mod string

// addMod loads a mod for this session alongside the user's own: Command
// Code's onSessionStart fires on startup and on /clear, /clone, /fork and
// /resume, with the conversation now current. A mod runs in the CLI's own
// process, which /reload respawns as a child in the same process group.
func addMod(target sessionreport.Target, command string, _ map[string]string) (string, error) {
	path := filepath.Join(target.HooksDir, "agent-manager-command-code.ts")
	source := target.Fill(mod)
	if err := atomicfile.WriteIfChanged(path, []byte(source), 0o644); err != nil {
		return "", err
	}
	return command + " --mod " + tmux.ShellQuote(path), nil
}
