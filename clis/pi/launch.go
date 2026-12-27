package pi

import (
	_ "embed"
	"path/filepath"
	"strings"

	"github.com/YoanWai/agent-manager/internal/atomicfile"
	"github.com/YoanWai/agent-manager/internal/sessionreport"
	"github.com/YoanWai/agent-manager/internal/tmux"
)

//go:embed extension.ts
var extension string

// Extension reports the conversation on each of events, for pi and the CLIs
// built on it. The report runs synchronously, so two switches in quick
// succession land in the order the agent made them. A task subagent loads the
// agent's extensions in the agent's own process, with no UI, so only a
// session that has one is the conversation the pane shows.
func Extension(target sessionreport.Target, reportFlags []string, events ...string) []byte {
	reportFlags = append([]string{"--tool", target.CLI}, reportFlags...)
	return []byte(strings.NewReplacer(
		`["AGENT_MANAGER_EVENT"]`, sessionreport.JSString(events),
		`["AGENT_MANAGER_FLAG"]`, sessionreport.JSString(reportFlags),
	).Replace(target.Fill(extension)))
}

// AddExtension loads the extension next to whatever extensions the user
// already has: pi and omp read -e anywhere on the line, any number of times.
func AddExtension(hooksDir, name string, source []byte, command string) (string, error) {
	path := filepath.Join(hooksDir, name)
	if err := atomicfile.WriteIfChanged(path, source, 0o644); err != nil {
		return "", err
	}
	return command + " -e " + tmux.ShellQuote(path), nil
}

func addExtension(target sessionreport.Target, command string, _ map[string]string) (string, error) {
	source := Extension(target, []string{sessionreport.SpawnedFlag}, "session_start")
	return AddExtension(target.HooksDir, "agent-manager-pi.ts", source, command)
}
