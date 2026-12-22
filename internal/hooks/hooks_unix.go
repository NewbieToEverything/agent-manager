//go:build !windows

package hooks

import (
	"os"

	"github.com/YoanWai/agent-manager/internal/status"
)

// installScriptExt names the install script sh runs.
const installScriptExt = ".install.sh"

func statusCommand(state string) string {
	return `printf ` + state + ` > "$` + EnvStatusFile + `"`
}

// readAgent sets a to the agent_id of the hook's input, which Claude Code
// writes on one line, only for a background agent and ahead of tool_input,
// whose own fields may share the name.
const readAgent = `a=$(sed -n 's/"tool_input".*//; s/.*"agent_id" *: *"\([^"]*\)".*/\1/p'); `

// askCommand writes waiting, naming the background agent that asks.
func askCommand() string {
	return readAgent + `printf '` + status.Waiting + `%s' "${a:+ $a}" > "$` + EnvStatusFile + `"`
}

// noticeCommand writes waiting unless the file already holds one, whose
// agent the notice does not name.
func noticeCommand() string {
	return `case $(cat "$` + EnvStatusFile + `" 2>/dev/null) in ` + status.Waiting + `*) ;; *) ` + statusCommand(status.Waiting) + `;; esac`
}

// toolCommand writes working, unless a background agent would overwrite a
// waiting that it did not raise.
func toolCommand() string {
	return readAgent + `s=$(cat "$` + EnvStatusFile + `" 2>/dev/null); ` +
		`if [ -z "$a" ] || [ "${s%% *}" != ` + status.Waiting + ` ] || [ "$s" = "` + status.Waiting + ` $a" ]; then ` + statusCommand(status.Working) + `; fi`
}

func sessionEndCommand() string {
	return `rm -f "$` + EnvStatusFile + `"`
}

func installScriptContent(body string) []byte {
	return []byte(body)
}

func readMailbox(path string) ([]byte, error) {
	return os.ReadFile(path)
}

func moveMailbox(from, to string) error {
	return os.Rename(from, to)
}
