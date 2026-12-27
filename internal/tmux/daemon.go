package tmux

import (
	"path/filepath"
	"slices"
)

// isDaemon reports whether a process's arguments are those of a daemon a CLI
// starts on demand, each named by how its arguments begin. Only the
// executable and the arguments right after it count, so an agent whose prompt
// quotes the command is not taken for it.
func isDaemon(args []string, daemons [][]string) bool {
	if len(args) == 0 {
		return false
	}
	named := append([]string{filepath.Base(args[0])}, args[1:]...)
	return slices.ContainsFunc(daemons, func(opening []string) bool {
		return len(named) >= len(opening) && slices.Equal(named[:len(opening)], opening)
	})
}
