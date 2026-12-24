package sessioncmd

import (
	"github.com/YoanWai/agent-manager/internal/store"
)

func (l *Lifecycle) IsShellTool(tool string) bool {
	return l.runtime.Config.Tools[tool].Shell
}

// DirectTerminalSelection preserves the terminal behavior of a single-agent
// operation while leaving independently managed agent descendants alone.
func DirectTerminalSelection(root store.Session, rows []store.Session, isShell func(string) bool) []store.Session {
	selected := []store.Session{root}
	for _, row := range rows {
		if row.ParentID == root.ID && isShell(row.Tool) {
			selected = append(selected, row)
		}
	}
	return selected
}
