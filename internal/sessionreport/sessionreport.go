// Package sessionreport is what the CLI folders share to have a running agent
// report every conversation it switches to, so a revive resumes the
// conversation the agent was on rather than the one it launched with. A CLI is
// wired through a launch flag or environment variable naming a file in the
// manager's own hooks directory, never through a file the user or the CLI
// owns. The tool name a report carries is the CLI's own, which the store
// matches against the session's row. A CLI with no such flag is followed
// instead, through what it keeps for itself.
package sessionreport

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/YoanWai/agent-manager/internal/tmux"
)

// HookCommand is the command a hook-config CLI runs: it reads the hook's JSON
// input on stdin and reports the string field key. exec makes the CLI that
// fired the hook the report's parent, which is how the report proves it
// comes from the session's own agent.
func HookCommand(target Target, key string) string {
	return "exec " + tmux.ShellQuote(target.Exe) + " track-conversation --tool " + target.CLI + " --key " + key
}

// SpawnedFlag lets a report come from below the launched process, for the npm
// CLIs a launcher such as a Volta shim spawns rather than execs.
const SpawnedFlag = "--spawned"

// Target is the launch a CLI's folder wires its own reporting into.
type Target struct {
	// CLI is the name the session's row runs, which a report has to carry.
	CLI string
	// Exe is the agent-manager binary a report runs.
	Exe string
	// HooksDir is the manager's own directory for generated files.
	HooksDir string
	// SettingsFile and StatusFile are this session's own files in it: what a
	// launch hands the CLI, and where the CLI's hooks write its status.
	SettingsFile string
	StatusFile   string
	// TelemetryFile is where a CLI logs this session's telemetry.
	TelemetryFile string
	// SessionID is the session's row, and Launch the stamp of this launch.
	SessionID string
	Launch    string
	// Tracks reports whether the launch records its agent's pid, which a
	// conversation report has to prove it comes from.
	Tracks bool
	// Cwd is the directory the agent starts in.
	Cwd string
}

// Unwired lets a launch go ahead when the tool cannot be wired: the
// agent runs as it did before this wiring existed, and the pane says so
// before the agent starts.
func Unwired(target Target, command, reason string) string {
	notice := fmt.Sprintf("agent-manager: %s will not report conversation switches, so revive reopens the conversation it started with: %s", target.CLI, reason)
	return "printf '%s\\n' " + tmux.ShellQuote(notice) + " >&2; " + command
}

// JSString quotes a value for the generated JavaScript and TypeScript
// sources, which read a JSON string literal as a string.
func JSString(value any) string {
	data, _ := json.Marshal(value)
	return string(data)
}

// Fill puts the binary and the CLI's name in a generated source, where it
// holds the strings "AGENT_MANAGER_EXE" and "AGENT_MANAGER_CLI".
func (target Target) Fill(source string) string {
	return strings.NewReplacer(
		`"AGENT_MANAGER_EXE"`, JSString(target.Exe),
		`"AGENT_MANAGER_CLI"`, JSString(target.CLI),
	).Replace(source)
}
