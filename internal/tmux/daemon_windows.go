package tmux

// processArgs names no arguments here: reading another process's command
// line means reading its memory, so the walk does not stop at Claude Code's
// daemon on Windows.
func processArgs(int) (args []string, alive bool) {
	return nil, true
}
