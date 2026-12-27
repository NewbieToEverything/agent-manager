package tmux

import (
	"fmt"
	"os"
	"slices"
	"strings"
)

// clientDisplayVariables are the graphical session variables an agent needs
// to reach the user's desktop display and clipboard. A tmux server keeps the
// environment it started with, so new panes otherwise inherit stale values.
var clientDisplayVariables = []string{
	"DISPLAY",
	"XAUTHORITY",
	"WAYLAND_DISPLAY",
	"XDG_RUNTIME_DIR",
	"DBUS_SESSION_BUS_ADDRESS",
}

// clientSSHVariables are the SSH markers a local client must clear and a real
// SSH client must keep.
var clientSSHVariables = []string{"SSH_CONNECTION", "SSH_CLIENT", "SSH_TTY"}

type clientEnvironmentVariable struct {
	name  string
	value string
}

// clientEnvironment returns the display and SSH variables the calling process
// contributes, in a stable order. Empty display variables are skipped so a
// sparse client environment never clears a value already in tmux. A local
// client (no SSH_CONNECTION) returns no SSH values and asks for the SSH
// variables to be marked removed; a real SSH client returns its non-empty SSH
// values.
func clientEnvironment() (set []clientEnvironmentVariable, unsetSSH bool) {
	for _, name := range clientDisplayVariables {
		if value := os.Getenv(name); value != "" {
			set = append(set, clientEnvironmentVariable{name: name, value: value})
		}
	}
	if os.Getenv("SSH_CONNECTION") == "" {
		return set, true
	}
	for _, name := range clientSSHVariables {
		if value := os.Getenv(name); value != "" {
			set = append(set, clientEnvironmentVariable{name: name, value: value})
		}
	}
	return set, false
}

// syncEnvironmentForSession updates only the target session's environment.
// The server-global table and every other session are left alone: the caller
// may be the desktop TUI, an SSH spawn, a nested spawn whose process still
// carries an older pane's SSH_* variables, or serve --background. A new pane
// gets the client's variables from its launch script, and a later split in
// this session reads them from the session environment updated here.
func (d *Driver) syncEnvironmentForSession(id string) error {
	commands := clientEnvironmentCommands(sessionName(id))
	if _, err := d.runIn(id, commandList(commands...)...); err != nil {
		return fmt.Errorf("tmux sync environment: %w", err)
	}
	return nil
}

// clientEnvironmentCommands builds the session-environment commands for one
// session. It never writes the server-global environment. A local client uses
// -r to mark stale SSH variables removed; a real SSH client sets its non-empty
// SSH values. Empty display variables are skipped.
func clientEnvironmentCommands(session string) [][]string {
	set, unsetSSH := clientEnvironment()
	commands := make([][]string, 0, len(set)+len(clientSSHVariables))
	for _, variable := range set {
		commands = append(commands, []string{
			"set-environment", "-t", session, variable.name, escapeCommandListValue(variable.value),
		})
	}
	if unsetSSH {
		for _, name := range clientSSHVariables {
			commands = append(commands, []string{"set-environment", "-t", session, "-r", name})
		}
	}
	return commands
}

// escapeCommandListValue keeps a literal trailing semicolon in an argument
// from being read as a command-list separator. Unix tmux unescapes it, while
// Windows listArgs converts the same encoding back for psmux.
func escapeCommandListValue(value string) string {
	if strings.HasSuffix(value, ";") {
		return strings.TrimSuffix(value, ";") + `\;`
	}
	return value
}

// displayFreeUpdateEnvironment removes the graphical variables this sync
// manages from an update-environment list, leaving every other entry in its
// order. It reports whether anything was removed.
func displayFreeUpdateEnvironment(entries []string) ([]string, bool) {
	remaining := make([]string, 0, len(entries))
	removed := false
	for _, entry := range entries {
		if slices.Contains(clientDisplayVariables, entry) {
			removed = true
			continue
		}
		remaining = append(remaining, entry)
	}
	return remaining, removed
}

// keepDisplayOnAttach removes the graphical variables from the target
// session's update-environment option. attach-session otherwise treats an
// attaching client without DISPLAY/XAUTHORITY as having removed them and
// undoes the values syncEnvironmentForSession just preserved. Other entries
// (SSH_AUTH_SOCK, KRB5CCNAME, SSH_CONNECTION, ...) stay so a real attach
// refreshes them. The option is read with -A so an unset session option uses
// its global value, while an explicit session value, including an explicit
// empty one, is kept as set. Only the target session is changed.
func (d *Driver) keepDisplayOnAttach(id string) error {
	session := sessionName(id)
	out, err := d.runIn(id, "show-options", "-A", "-v", "-t", session, "update-environment")
	if err != nil {
		return fmt.Errorf("tmux read update-environment: %w", err)
	}
	remaining, removed := displayFreeUpdateEnvironment(strings.Fields(out))
	if !removed {
		return nil
	}
	if _, err := d.runIn(id, "set-option", "-t", session, "update-environment", strings.Join(remaining, " ")); err != nil {
		return fmt.Errorf("tmux update update-environment: %w", err)
	}
	return nil
}

// respawnPane restarts the agent pane without a command, so tmux starts it
// with its own default-shell or default-command (as a login shell) after the
// session environment has been updated.
func (d *Driver) respawnPane(id, cwd string) error {
	if _, err := d.run("respawn-pane", "-k", "-t", PaneTarget(id), "-c", cwd); err != nil {
		return fmt.Errorf("tmux respawn pane: %w", err)
	}
	return nil
}
