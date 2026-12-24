package tmux

import (
	"fmt"
	"os"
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

// SyncEnvironment mirrors the client process's display and SSH environment
// into every managed tmux server and its sessions.
//
// A local client has no SSH_CONNECTION. SSH_* variables still in tmux belong
// to an earlier SSH connection, so those variables are marked removed with
// -gr on the server-global environment and -r on each session. The marker
// (-SSH_CONNECTION) is what new panes read, and it prevents them falling
// back to the server's startup environment; unsetting the entry only drops
// it from the table. A real SSH client instead keeps its non-empty SSH_*.
func (d *Driver) SyncEnvironment() error {
	return d.eachServer(func(id string) error {
		if err := d.syncEnvironmentIn(id); err != nil {
			if noServer(commandOutput(err)) {
				return nil
			}
			return fmt.Errorf("tmux sync environment: %w", err)
		}
		return nil
	})
}

// syncEnvironmentForSession syncs the global environment and one managed
// session, so attach and in-pane relaunch touch only the target session
// rather than every managed session on the server.
func (d *Driver) syncEnvironmentForSession(id string) error {
	if err := d.syncEnvironmentIn(id); err != nil {
		if noServer(commandOutput(err)) {
			return nil
		}
		return fmt.Errorf("tmux sync environment: %w", err)
	}
	return nil
}

func (d *Driver) syncEnvironmentIn(id string) error {
	global := clientEnvironmentCommands("")
	if len(global) == 0 {
		return nil
	}
	if _, err := d.runIn(id, commandList(global...)...); err != nil {
		return err
	}
	sessions, err := d.environmentSessions(id)
	if err != nil {
		return err
	}
	if len(sessions) == 0 {
		return nil
	}
	// Keep each command list well under tmux's ~8 KB invocation ceiling even
	// when many managed sessions are open.
	const batchLimit = 4096
	var batch [][]string
	size := 0
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		_, err := d.runIn(id, commandList(batch...)...)
		batch, size = nil, 0
		return err
	}
	for _, name := range sessions {
		commands := clientEnvironmentCommands(name)
		commandSize := 0
		for _, command := range commands {
			for _, arg := range command {
				commandSize += len(arg) + 1
			}
		}
		if len(batch) > 0 && size+commandSize > batchLimit {
			if err := flush(); err != nil {
				return err
			}
		}
		batch = append(batch, commands...)
		size += commandSize
	}
	return flush()
}

// environmentSessions lists the managed sessions on the server id names.
// psmux gives each server one managed session and passes its id; tmux shares
// one server for all sessions.
func (d *Driver) environmentSessions(id string) ([]string, error) {
	if id != "" {
		return []string{sessionName(id)}, nil
	}
	out, err := d.run("list-sessions", "-F", "#{session_name}")
	if err != nil {
		if noServer(commandOutput(err)) {
			return nil, nil
		}
		return nil, err
	}
	var names []string
	for _, line := range strings.Split(out, "\n") {
		name := strings.TrimSpace(line)
		if strings.HasPrefix(name, prefix) {
			names = append(names, name)
		}
	}
	return names, nil
}

// clientEnvironmentCommands builds the set-environment commands for target;
// an empty target is the server-global environment and otherwise names a
// session. Empty display variables are skipped so a value already in tmux is
// never cleared by a sparse client environment.
func clientEnvironmentCommands(target string) [][]string {
	var commands [][]string
	add := func(name string, remove bool) {
		value := os.Getenv(name)
		if !remove && value == "" {
			return
		}
		command := []string{"set-environment"}
		if remove && target == "" {
			command = append(command, "-gr", name)
		} else {
			if target == "" {
				command = append(command, "-g")
			} else {
				command = append(command, "-t", target)
			}
			if remove {
				command = append(command, "-r", name)
			} else {
				command = append(command, name, value)
			}
		}
		commands = append(commands, command)
	}
	for _, name := range clientDisplayVariables {
		add(name, false)
	}
	if os.Getenv("SSH_CONNECTION") == "" {
		for _, name := range clientSSHVariables {
			add(name, true)
		}
	} else {
		for _, name := range clientSSHVariables {
			add(name, false)
		}
	}
	return commands
}
