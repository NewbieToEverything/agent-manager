package tmux

import "path/filepath"

// claudeDaemon reports whether a process's arguments are Claude Code's
// daemon, which `claude --bg`, /background and the agent view start on
// demand. Only the executable and the arguments right after it count, so
// an agent whose prompt quotes the command is not taken for it.
func claudeDaemon(args []string) bool {
	return len(args) >= 3 && filepath.Base(args[0]) == "claude" && args[1] == "daemon" && args[2] == "run"
}
