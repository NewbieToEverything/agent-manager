//go:build !windows

package tmux

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

type isolatedTmuxServer struct {
	dir        string
	socket     string
	runtimeDir string
	driver     *Driver
}

func startIsolatedTmuxServer(t *testing.T, serverVars map[string]string) *isolatedTmuxServer {
	t.Helper()
	if _, err := exec.LookPath(Binary); err != nil {
		t.Skip(Binary + " not installed")
	}
	dir, err := os.MkdirTemp("/tmp", "amenv-")
	testenv.Must(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	home := filepath.Join(dir, "home")
	testenv.Must(t, os.Mkdir(home, 0o700))
	configDir := filepath.Join(dir, "config")
	testenv.Must(t, os.Mkdir(configDir, 0o700))
	runtimeDir := filepath.Join(dir, "runtime")
	testenv.Must(t, os.Mkdir(runtimeDir, 0o700))
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", configDir)
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
	t.Setenv("AGENT_MANAGER_CONFIG_DIR", filepath.Join(configDir, "agent-manager"))
	t.Setenv("TMUX_TMPDIR", dir)
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	t.Setenv("SHELL", "/bin/sh")

	socket := "env"
	start := exec.Command(Binary, SocketArgs(socket, "new-session", "-d", "-s", "am_anchor", "sleep 300")...)
	start.Env = isolatedServerEnv(dir, home, configDir, serverVars)
	if out, err := start.CombinedOutput(); err != nil {
		t.Fatalf("start isolated tmux server: %v: %s", err, out)
	}
	t.Cleanup(func() {
		kill := exec.Command(Binary, SocketArgs(socket, "kill-server")...)
		kill.Env = isolatedServerEnv(dir, home, configDir, nil)
		_ = kill.Run()
	})
	driver, err := NewWithSocket(socket)
	testenv.Must(t, err)
	return &isolatedTmuxServer{dir: dir, socket: socket, runtimeDir: runtimeDir, driver: driver}
}

func isolatedServerEnv(dir, home, configDir string, extra map[string]string) []string {
	skip := map[string]bool{
		"HOME": true, "XDG_CONFIG_HOME": true, "XDG_RUNTIME_DIR": true,
		"AGENT_MANAGER_CONFIG_DIR": true, "TMUX_TMPDIR": true, "TMUX": true, "TMUX_PANE": true,
		"SHELL": true, "DISPLAY": true, "XAUTHORITY": true, "WAYLAND_DISPLAY": true,
		"DBUS_SESSION_BUS_ADDRESS": true, "SSH_CONNECTION": true, "SSH_CLIENT": true, "SSH_TTY": true,
		"BASH_ENV": true,
	}
	var env []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if !skip[name] {
			env = append(env, entry)
		}
	}
	env = append(env,
		"HOME="+home,
		"XDG_CONFIG_HOME="+configDir,
		"AGENT_MANAGER_CONFIG_DIR="+filepath.Join(configDir, "agent-manager"),
		"TMUX_TMPDIR="+dir,
		"SHELL=/bin/sh",
	)
	for name, value := range extra {
		env = append(env, name+"="+value)
	}
	return env
}

func unsetProcessEnv(t *testing.T, name string) {
	t.Helper()
	if value, ok := os.LookupEnv(name); ok {
		t.Cleanup(func() { _ = os.Setenv(name, value) })
		testenv.Must(t, os.Unsetenv(name))
	}
}

func setClientEnvironment(t *testing.T, values map[string]string) {
	t.Helper()
	for _, name := range clientDisplayVariables {
		unsetProcessEnv(t, name)
	}
	for _, name := range clientSSHVariables {
		unsetProcessEnv(t, name)
	}
	for name, value := range values {
		t.Setenv(name, value)
	}
}

func environmentWith(extra map[string]string) []string {
	var env []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if _, overridden := extra[name]; overridden {
			continue
		}
		env = append(env, entry)
	}
	for name, value := range extra {
		env = append(env, name+"="+value)
	}
	return env
}

func showEnvironment(t *testing.T, driver *Driver, target string) string {
	t.Helper()
	args := []string{"show-environment"}
	if target == "" {
		args = append(args, "-g")
	} else {
		args = append(args, "-t", target)
	}
	out, err := driver.run(args...)
	if err != nil {
		t.Fatalf("tmux %v: %v", args, err)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}

func environmentLine(t *testing.T, driver *Driver, target, name string) string {
	t.Helper()
	args := []string{"show-environment"}
	if target == "" {
		args = append(args, "-g")
	} else {
		args = append(args, "-t", target)
	}
	args = append(args, name)
	out, err := driver.run(args...)
	if err != nil {
		if strings.Contains(commandOutput(err), "unknown variable") {
			return ""
		}
		t.Fatalf("tmux %v: %v", args, err)
	}
	return strings.TrimSpace(out)
}

func assertEnvironmentValue(t *testing.T, driver *Driver, target, name, want string) {
	t.Helper()
	if got := environmentLine(t, driver, target, name); got != want {
		t.Errorf("target %q %s = %q, want %q", target, name, got, want)
	}
}

func assertNoSSHValues(t *testing.T, driver *Driver, target string) {
	t.Helper()
	table := showEnvironment(t, driver, target)
	for _, line := range strings.Split(table, "\n") {
		for _, name := range clientSSHVariables {
			if strings.HasPrefix(line, name+"=") {
				t.Errorf("target %q kept an SSH value: %s", target, line)
			}
		}
	}
}

func setEnvironmentValue(t *testing.T, driver *Driver, target, name, value string) {
	t.Helper()
	args := []string{"set-environment"}
	if target == "" {
		args = append(args, "-g")
	} else {
		args = append(args, "-t", target)
	}
	args = append(args, name, value)
	if _, err := driver.run(args...); err != nil {
		t.Fatalf("tmux %v: %v", args, err)
	}
}

func hasEnvironmentCommand(commands [][]string, want ...string) bool {
	for _, command := range commands {
		if slices.Equal(command, want) {
			return true
		}
	}
	return false
}

func parsePaneEnvironment(content string) map[string]string {
	values := map[string]string{}
	for _, line := range strings.Split(content, "\n") {
		if name, value, ok := strings.Cut(line, "="); ok {
			values[name] = value
		}
	}
	return values
}

func waitForPaneEnvironment(t *testing.T, driver *Driver, id, path string) map[string]string {
	t.Helper()
	return parsePaneEnvironment(waitForFile(t, driver, id, path))
}

func assertPaneEnvironment(t *testing.T, got map[string]string, want map[string]string, noSSH bool) {
	t.Helper()
	if noSSH {
		for _, name := range clientSSHVariables {
			if value, ok := got[name]; ok {
				t.Errorf("pane environment kept %s=%q", name, value)
			}
		}
	}
	for name, value := range want {
		if got[name] != value {
			t.Errorf("pane environment %s = %q, want %q", name, got[name], value)
		}
	}
}

func newRawSession(t *testing.T, driver *Driver, name, command string) {
	t.Helper()
	if _, err := driver.run("new-session", "-d", "-s", name, command); err != nil {
		t.Fatalf("new-session %s: %v", name, err)
	}
	t.Cleanup(func() { _, _ = driver.run("kill-session", "-t", name) })
}

func splitPaneEnvironment(t *testing.T, server *isolatedTmuxServer, session, waitID, outFile string) map[string]string {
	t.Helper()
	if _, err := server.driver.run("split-window", "-t", session, "-d", "env > "+ShellQuote(outFile)+"; sleep 30"); err != nil {
		t.Fatalf("split-window in %s: %v", session, err)
	}
	return waitForPaneEnvironment(t, server.driver, waitID, outFile)
}

func newEnvironmentID(prefix string) string {
	return prefix + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
}

func TestClientEnvironmentCommandsOnlyTargetSession(t *testing.T) {
	t.Run("local", func(t *testing.T) {
		setClientEnvironment(t, map[string]string{
			"DISPLAY":         ":42",
			"WAYLAND_DISPLAY": "wayland-9",
		})
		commands := clientEnvironmentCommands("am_target")
		for _, command := range commands {
			if slices.Contains(command, "-g") || slices.Contains(command, "-gr") || slices.Contains(command, "-gu") {
				t.Fatalf("command writes the global environment: %v", command)
			}
			if len(command) < 3 || command[0] != "set-environment" || command[1] != "-t" || command[2] != "am_target" {
				t.Fatalf("command does not target am_target: %v", command)
			}
		}
		if !hasEnvironmentCommand(commands, "set-environment", "-t", "am_target", "DISPLAY", ":42") {
			t.Fatalf("commands = %v, want DISPLAY set on am_target", commands)
		}
		if !hasEnvironmentCommand(commands, "set-environment", "-t", "am_target", "WAYLAND_DISPLAY", "wayland-9") {
			t.Fatalf("commands = %v, want WAYLAND_DISPLAY set on am_target", commands)
		}
		for _, name := range clientSSHVariables {
			if !hasEnvironmentCommand(commands, "set-environment", "-t", "am_target", "-r", name) {
				t.Fatalf("commands = %v, want set-environment -t am_target -r %s", commands, name)
			}
		}
		for _, command := range commands {
			if slices.Contains(command, "XAUTHORITY") || slices.Contains(command, "XDG_RUNTIME_DIR") || slices.Contains(command, "DBUS_SESSION_BUS_ADDRESS") {
				t.Errorf("empty display variable was written: %v", command)
			}
		}
	})

	t.Run("ssh", func(t *testing.T) {
		setClientEnvironment(t, map[string]string{
			"SSH_CONNECTION": "203.0.113.7 51022 198.51.100.2 22",
			"SSH_CLIENT":     "203.0.113.7 51022 22",
			"DISPLAY":        "localhost:10.0",
		})
		commands := clientEnvironmentCommands("am_target")
		for _, command := range commands {
			if slices.Contains(command, "-g") || slices.Contains(command, "-gr") || slices.Contains(command, "-gu") {
				t.Fatalf("command writes the global environment: %v", command)
			}
			if slices.Contains(command, "-r") {
				t.Fatalf("SSH command marked a variable removed: %v", command)
			}
		}
		if !hasEnvironmentCommand(commands, "set-environment", "-t", "am_target", "SSH_CONNECTION", "203.0.113.7 51022 198.51.100.2 22") {
			t.Fatalf("commands = %v, want SSH_CONNECTION value on am_target", commands)
		}
		if !hasEnvironmentCommand(commands, "set-environment", "-t", "am_target", "SSH_CLIENT", "203.0.113.7 51022 22") {
			t.Fatalf("commands = %v, want SSH_CLIENT value on am_target", commands)
		}
		if !hasEnvironmentCommand(commands, "set-environment", "-t", "am_target", "DISPLAY", "localhost:10.0") {
			t.Fatalf("commands = %v, want DISPLAY value on am_target", commands)
		}
		for _, command := range commands {
			if slices.Contains(command, "SSH_TTY") {
				t.Errorf("empty SSH_TTY was written: %v", command)
			}
		}
	})
}

func TestClientEnvironmentCommandsEscapeTrailingSemicolon(t *testing.T) {
	setClientEnvironment(t, map[string]string{"XAUTHORITY": "/tmp/auth;"})
	local := clientEnvironmentCommands("am_target")
	if !hasEnvironmentCommand(local, "set-environment", "-t", "am_target", "XAUTHORITY", `/tmp/auth\;`) {
		t.Fatalf("local commands = %v, want escaped XAUTHORITY value", local)
	}

	setClientEnvironment(t, map[string]string{
		"SSH_CONNECTION": "203.0.113.7 51022 198.51.100.2 22;",
		"SSH_TTY":        "/dev/pts/7;",
	})
	remote := clientEnvironmentCommands("am_target")
	if !hasEnvironmentCommand(remote, "set-environment", "-t", "am_target", "SSH_CONNECTION", `203.0.113.7 51022 198.51.100.2 22\;`) {
		t.Fatalf("SSH commands = %v, want escaped SSH_CONNECTION value", remote)
	}
	if !hasEnvironmentCommand(remote, "set-environment", "-t", "am_target", "SSH_TTY", `/dev/pts/7\;`) {
		t.Fatalf("SSH commands = %v, want escaped SSH_TTY value", remote)
	}
}

func TestLocalClientCreateAndSplitGetDisplayWithoutStaleSSH(t *testing.T) {
	server := startIsolatedTmuxServer(t, map[string]string{
		"SSH_CONNECTION": "198.51.100.2 22 203.0.113.7 51022",
		"SSH_CLIENT":     "203.0.113.7 51022 22",
		"SSH_TTY":        "/dev/pts/7",
	})
	setClientEnvironment(t, map[string]string{})
	newRawSession(t, server.driver, "am_other", "sleep 60")
	setEnvironmentValue(t, server.driver, "am_other", "DISPLAY", ":77")
	globalBefore := showEnvironment(t, server.driver, "")
	otherBefore := showEnvironment(t, server.driver, "am_other")

	display := map[string]string{
		"DISPLAY":                  ":0",
		"XAUTHORITY":               filepath.Join(server.dir, "xauthority"),
		"WAYLAND_DISPLAY":          "wayland-9",
		"XDG_RUNTIME_DIR":          server.runtimeDir,
		"DBUS_SESSION_BUS_ADDRESS": "unix:path=" + server.runtimeDir + "/bus",
	}
	setClientEnvironment(t, display)
	id := newEnvironmentID("envlocal")
	outFile := filepath.Join(server.dir, "local-pane-env")
	if err := server.driver.Create(id, server.dir, "env > "+ShellQuote(outFile)+"; sleep 30", nil, 0, 0); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { _ = server.driver.Kill(id) })

	assertPaneEnvironment(t, waitForPaneEnvironment(t, server.driver, id, outFile), display, true)
	for name, value := range display {
		assertEnvironmentValue(t, server.driver, sessionName(id), name, name+"="+value)
	}
	for _, name := range clientSSHVariables {
		assertEnvironmentValue(t, server.driver, sessionName(id), name, "-"+name)
	}
	if got := showEnvironment(t, server.driver, ""); got != globalBefore {
		t.Errorf("global environment changed:\nbefore:\n%s\nafter:\n%s", globalBefore, got)
	}
	if got := showEnvironment(t, server.driver, "am_other"); got != otherBefore {
		t.Errorf("other session environment changed:\nbefore:\n%s\nafter:\n%s", otherBefore, got)
	}

	splitFile := filepath.Join(server.dir, "local-split-env")
	splitEnv := splitPaneEnvironment(t, server, sessionName(id), id, splitFile)
	assertPaneEnvironment(t, splitEnv, display, true)
	if got := showEnvironment(t, server.driver, ""); got != globalBefore {
		t.Errorf("global environment changed after split:\nbefore:\n%s\nafter:\n%s", globalBefore, got)
	}
	if got := showEnvironment(t, server.driver, "am_other"); got != otherBefore {
		t.Errorf("other session environment changed after split:\nbefore:\n%s\nafter:\n%s", otherBefore, got)
	}
}

func TestSSHSpawnLeavesExistingDesktopSessionAlone(t *testing.T) {
	server := startIsolatedTmuxServer(t, map[string]string{"DISPLAY": ":0"})
	setClientEnvironment(t, map[string]string{"DISPLAY": ":0"})
	newRawSession(t, server.driver, "am_desktop", "sleep 60")
	setEnvironmentValue(t, server.driver, "am_desktop", "DISPLAY", ":0")
	assertNoSSHValues(t, server.driver, "am_desktop")
	globalBefore := showEnvironment(t, server.driver, "")
	desktopBefore := showEnvironment(t, server.driver, "am_desktop")

	sshEnv := map[string]string{
		"SSH_CONNECTION": "203.0.113.7 51022 198.51.100.2 22",
		"SSH_CLIENT":     "203.0.113.7 51022 22",
		"SSH_TTY":        "/dev/pts/11",
		"DISPLAY":        "localhost:10.0",
	}
	setClientEnvironment(t, sshEnv)
	id := newEnvironmentID("envssh")
	outFile := filepath.Join(server.dir, "ssh-pane-env")
	if err := server.driver.Create(id, server.dir, "env > "+ShellQuote(outFile)+"; sleep 30", nil, 0, 0); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { _ = server.driver.Kill(id) })

	assertPaneEnvironment(t, waitForPaneEnvironment(t, server.driver, id, outFile), map[string]string{
		"DISPLAY":        "localhost:10.0",
		"SSH_CONNECTION": sshEnv["SSH_CONNECTION"],
		"SSH_CLIENT":     sshEnv["SSH_CLIENT"],
		"SSH_TTY":        sshEnv["SSH_TTY"],
	}, false)
	if got := showEnvironment(t, server.driver, "am_desktop"); got != desktopBefore {
		t.Errorf("existing desktop session changed:\nbefore:\n%s\nafter:\n%s", desktopBefore, got)
	}
	if got := showEnvironment(t, server.driver, ""); got != globalBefore {
		t.Errorf("global environment changed:\nbefore:\n%s\nafter:\n%s", globalBefore, got)
	}
	assertNoSSHValues(t, server.driver, "am_desktop")
	assertEnvironmentValue(t, server.driver, "am_desktop", "DISPLAY", "DISPLAY=:0")

	splitEnv := splitPaneEnvironment(t, server, "am_desktop", "desktop", filepath.Join(server.dir, "desktop-split-env"))
	assertPaneEnvironment(t, splitEnv, map[string]string{"DISPLAY": ":0"}, true)
	if got := showEnvironment(t, server.driver, "am_desktop"); got != desktopBefore {
		t.Errorf("existing desktop session changed after split:\nbefore:\n%s\nafter:\n%s", desktopBefore, got)
	}
}

func TestStaleSSHPaneSpawnLeavesExistingDesktopSessionAlone(t *testing.T) {
	server := startIsolatedTmuxServer(t, map[string]string{"DISPLAY": ":0"})
	setClientEnvironment(t, map[string]string{"DISPLAY": ":0"})
	newRawSession(t, server.driver, "am_desktop", "sleep 60")
	setEnvironmentValue(t, server.driver, "am_desktop", "DISPLAY", ":0")
	globalBefore := showEnvironment(t, server.driver, "")
	desktopBefore := showEnvironment(t, server.driver, "am_desktop")

	// A spawn from inside a pane that was created over SSH still inherits
	// that connection's SSH markers.
	setClientEnvironment(t, map[string]string{
		"SSH_CONNECTION": "198.51.100.2 22 203.0.113.7 51022",
		"SSH_CLIENT":     "203.0.113.7 51022 22",
		"SSH_TTY":        "/dev/pts/7",
	})
	id := newEnvironmentID("envstale")
	outFile := filepath.Join(server.dir, "stale-pane-env")
	if err := server.driver.Create(id, server.dir, "env > "+ShellQuote(outFile)+"; sleep 30", nil, 0, 0); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { _ = server.driver.Kill(id) })
	waitForPaneEnvironment(t, server.driver, id, outFile)

	if got := showEnvironment(t, server.driver, "am_desktop"); got != desktopBefore {
		t.Errorf("existing desktop session changed:\nbefore:\n%s\nafter:\n%s", desktopBefore, got)
	}
	if got := showEnvironment(t, server.driver, ""); got != globalBefore {
		t.Errorf("global environment changed:\nbefore:\n%s\nafter:\n%s", globalBefore, got)
	}
	assertNoSSHValues(t, server.driver, "am_desktop")
	assertEnvironmentValue(t, server.driver, "am_desktop", "DISPLAY", "DISPLAY=:0")

	splitEnv := splitPaneEnvironment(t, server, "am_desktop", "desktop", filepath.Join(server.dir, "stale-desktop-split-env"))
	assertPaneEnvironment(t, splitEnv, map[string]string{"DISPLAY": ":0"}, true)
}

func TestSparseClientDisplayPreservesExistingValues(t *testing.T) {
	old := map[string]string{
		"DISPLAY":                  ":77",
		"XAUTHORITY":               "/tmp/am-old-xauthority",
		"WAYLAND_DISPLAY":          "wayland-old",
		"XDG_RUNTIME_DIR":          "/tmp/am-old-runtime",
		"DBUS_SESSION_BUS_ADDRESS": "unix:path=/tmp/am-old-bus",
	}
	server := startIsolatedTmuxServer(t, old)
	setClientEnvironment(t, map[string]string{"DISPLAY": ":1"})
	newRawSession(t, server.driver, "am_target", "sleep 60")
	for name, value := range old {
		setEnvironmentValue(t, server.driver, "am_target", name, value)
	}
	globalBefore := showEnvironment(t, server.driver, "")

	setClientEnvironment(t, map[string]string{
		"DISPLAY":         ":42",
		"WAYLAND_DISPLAY": "wayland-new",
	})
	if err := server.driver.syncEnvironmentForSession("target"); err != nil {
		t.Fatalf("syncEnvironmentForSession: %v", err)
	}
	want := map[string]string{
		"DISPLAY":                  ":42",
		"XAUTHORITY":               old["XAUTHORITY"],
		"WAYLAND_DISPLAY":          "wayland-new",
		"XDG_RUNTIME_DIR":          old["XDG_RUNTIME_DIR"],
		"DBUS_SESSION_BUS_ADDRESS": old["DBUS_SESSION_BUS_ADDRESS"],
	}
	for name, value := range want {
		assertEnvironmentValue(t, server.driver, "am_target", name, name+"="+value)
	}
	for _, name := range clientSSHVariables {
		assertEnvironmentValue(t, server.driver, "am_target", name, "-"+name)
	}
	if got := showEnvironment(t, server.driver, ""); got != globalBefore {
		t.Errorf("global environment changed:\nbefore:\n%s\nafter:\n%s", globalBefore, got)
	}
}

func TestPrepareAttachSyncsOnlyTargetSession(t *testing.T) {
	server := startIsolatedTmuxServer(t, map[string]string{"DISPLAY": ":1"})
	setClientEnvironment(t, map[string]string{"DISPLAY": ":1"})
	newRawSession(t, server.driver, "am_target", "sleep 60")
	newRawSession(t, server.driver, "am_other", "sleep 60")
	setEnvironmentValue(t, server.driver, "am_target", "DISPLAY", ":1")
	setEnvironmentValue(t, server.driver, "am_other", "DISPLAY", ":9")
	setEnvironmentValue(t, server.driver, "am_other", "SSH_CONNECTION", "other-ssh")
	globalBefore := showEnvironment(t, server.driver, "")
	otherBefore := showEnvironment(t, server.driver, "am_other")

	setClientEnvironment(t, map[string]string{"DISPLAY": ":42"})
	if err := server.driver.PrepareAttach("target"); err != nil {
		t.Fatalf("PrepareAttach: %v", err)
	}
	assertEnvironmentValue(t, server.driver, "am_target", "DISPLAY", "DISPLAY=:42")
	for _, name := range clientSSHVariables {
		assertEnvironmentValue(t, server.driver, "am_target", name, "-"+name)
	}
	if got := showEnvironment(t, server.driver, "am_other"); got != otherBefore {
		t.Errorf("other session changed:\nbefore:\n%s\nafter:\n%s", otherBefore, got)
	}
	if got := showEnvironment(t, server.driver, ""); got != globalBefore {
		t.Errorf("global environment changed:\nbefore:\n%s\nafter:\n%s", globalBefore, got)
	}
}

func TestRunInPaneSyncsOnlyTargetSessionAndLaunchEnvironment(t *testing.T) {
	server := startIsolatedTmuxServer(t, map[string]string{
		"DISPLAY":        ":1",
		"SSH_CONNECTION": "198.51.100.2 22 203.0.113.7 51022",
		"SSH_CLIENT":     "203.0.113.7 51022 22",
		"SSH_TTY":        "/dev/pts/7",
	})
	setClientEnvironment(t, map[string]string{
		"SSH_CONNECTION": "198.51.100.2 22 203.0.113.7 51022",
		"SSH_CLIENT":     "203.0.113.7 51022 22",
		"SSH_TTY":        "/dev/pts/7",
		"DISPLAY":        ":1",
	})
	id := newEnvironmentID("envrerun")
	if err := server.driver.Create(id, server.dir, "exec /bin/sh", nil, 80, 24); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { _ = server.driver.Kill(id) })
	newRawSession(t, server.driver, "am_other", "sleep 60")
	setEnvironmentValue(t, server.driver, "am_other", "DISPLAY", ":9")
	setEnvironmentValue(t, server.driver, "am_other", "SSH_CONNECTION", "other-ssh")
	globalBefore := showEnvironment(t, server.driver, "")
	otherBefore := showEnvironment(t, server.driver, "am_other")

	setClientEnvironment(t, map[string]string{"DISPLAY": ":44"})
	envFile := filepath.Join(server.dir, "rerun-env")
	command := "env > " + ShellQuote(envFile)
	if err := server.driver.RunInPane(id, map[string]string{}, command); err != nil {
		t.Fatalf("RunInPane: %v", err)
	}
	assertPaneEnvironment(t, waitForPaneEnvironment(t, server.driver, id, envFile), map[string]string{"DISPLAY": ":44"}, true)
	assertEnvironmentValue(t, server.driver, sessionName(id), "DISPLAY", "DISPLAY=:44")
	for _, name := range clientSSHVariables {
		assertEnvironmentValue(t, server.driver, sessionName(id), name, "-"+name)
	}
	if got := showEnvironment(t, server.driver, "am_other"); got != otherBefore {
		t.Errorf("other session changed:\nbefore:\n%s\nafter:\n%s", otherBefore, got)
	}
	if got := showEnvironment(t, server.driver, ""); got != globalBefore {
		t.Errorf("global environment changed:\nbefore:\n%s\nafter:\n%s", globalBefore, got)
	}
}

func TestCreateEscapesClientEnvironmentValues(t *testing.T) {
	t.Run("local", func(t *testing.T) {
		server := startIsolatedTmuxServer(t, map[string]string{
			"SSH_CONNECTION": "198.51.100.2 22 203.0.113.7 51022",
			"SSH_CLIENT":     "203.0.113.7 51022 22",
			"SSH_TTY":        "/dev/pts/7",
		})
		injected := filepath.Join(server.dir, "injected")
		nasty := "a b 'q' \"dq\"; touch " + injected + "; echo $HOME;"
		setClientEnvironment(t, map[string]string{
			"DISPLAY":    ":42",
			"XAUTHORITY": nasty,
		})
		id := newEnvironmentID("envescape")
		outFile := filepath.Join(server.dir, "escape-pane-env")
		if err := server.driver.Create(id, server.dir, "env > "+ShellQuote(outFile)+"; sleep 30", nil, 0, 0); err != nil {
			t.Fatalf("Create: %v", err)
		}
		t.Cleanup(func() { _ = server.driver.Kill(id) })

		assertPaneEnvironment(t, waitForPaneEnvironment(t, server.driver, id, outFile), map[string]string{
			"DISPLAY":    ":42",
			"XAUTHORITY": nasty,
		}, true)
		assertEnvironmentValue(t, server.driver, sessionName(id), "XAUTHORITY", "XAUTHORITY="+nasty)
		if _, err := os.Stat(injected); !os.IsNotExist(err) {
			t.Fatalf("environment value executed a command: %v", err)
		}
	})

	t.Run("ssh", func(t *testing.T) {
		server := startIsolatedTmuxServer(t, map[string]string{
			"DISPLAY":        ":1",
			"SSH_CONNECTION": "198.51.100.2 22 203.0.113.7 51022",
		})
		injected := filepath.Join(server.dir, "injected")
		nasty := "ssh tty 'q' \"dq\"; touch " + injected + "; echo $HOME;"
		sshEnv := map[string]string{
			"SSH_CONNECTION": "203.0.113.7 51022 198.51.100.2 22",
			"SSH_CLIENT":     "203.0.113.7 51022 22",
			"SSH_TTY":        nasty,
			"DISPLAY":        ":43",
		}
		setClientEnvironment(t, sshEnv)
		id := newEnvironmentID("envssh")
		outFile := filepath.Join(server.dir, "ssh-escape-pane-env")
		if err := server.driver.Create(id, server.dir, "env > "+ShellQuote(outFile)+"; sleep 30", nil, 0, 0); err != nil {
			t.Fatalf("Create: %v", err)
		}
		t.Cleanup(func() { _ = server.driver.Kill(id) })

		assertPaneEnvironment(t, waitForPaneEnvironment(t, server.driver, id, outFile), sshEnv, false)
		assertEnvironmentValue(t, server.driver, sessionName(id), "SSH_TTY", "SSH_TTY="+nasty)
		if _, err := os.Stat(injected); !os.IsNotExist(err) {
			t.Fatalf("environment value executed a command: %v", err)
		}
	})
}

func TestEnsureBindingsLeavesEnvironmentAlone(t *testing.T) {
	server := startIsolatedTmuxServer(t, map[string]string{"DISPLAY": ":0"})
	setClientEnvironment(t, map[string]string{"DISPLAY": ":0"})
	newRawSession(t, server.driver, "am_desktop", "sleep 60")
	setEnvironmentValue(t, server.driver, "am_desktop", "DISPLAY", ":0")
	globalBefore := showEnvironment(t, server.driver, "")
	desktopBefore := showEnvironment(t, server.driver, "am_desktop")

	setClientEnvironment(t, map[string]string{
		"SSH_CONNECTION": "203.0.113.7 51022 198.51.100.2 22",
		"SSH_CLIENT":     "203.0.113.7 51022 22",
		"SSH_TTY":        "/dev/pts/11",
		"DISPLAY":        "localhost:10.0",
	})
	if err := server.driver.EnsureBindings(); err != nil {
		t.Fatalf("EnsureBindings: %v", err)
	}
	if got := showEnvironment(t, server.driver, "am_desktop"); got != desktopBefore {
		t.Errorf("existing session changed:\nbefore:\n%s\nafter:\n%s", desktopBefore, got)
	}
	if got := showEnvironment(t, server.driver, ""); got != globalBefore {
		t.Errorf("global environment changed:\nbefore:\n%s\nafter:\n%s", globalBefore, got)
	}
	assertNoSSHValues(t, server.driver, "am_desktop")
}

func stubEnvironmentDriver(t *testing.T, server *isolatedTmuxServer, body string) *Driver {
	t.Helper()
	real, err := exec.LookPath(Binary)
	if err != nil {
		t.Skip(Binary + " not installed")
	}
	stub := filepath.Join(server.dir, "tmux-env-stub")
	script := "#!/bin/sh\nREAL=" + ShellQuote(real) + "\n" + body
	testenv.Must(t, os.WriteFile(stub, []byte(script), 0o700))
	return &Driver{bin: stub, socket: server.socket}
}

func TestSyncEnvironmentForSessionPropagatesError(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	server := startIsolatedTmuxServer(t, nil)
	driver := stubEnvironmentDriver(t, server, `for arg in "$@"; do
  if [ "$arg" = "set-environment" ]; then
    echo "permission denied" >&2
    exit 1
  fi
done
exec "$REAL" "$@"
`)
	setClientEnvironment(t, map[string]string{"DISPLAY": ":43"})
	err := driver.syncEnvironmentForSession("target")
	if err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("syncEnvironmentForSession error = %v, want the real synchronization failure", err)
	}
}

func TestCreateExplicitProfileDisplayWinsOverClientAndClearsSSH(t *testing.T) {
	server := startIsolatedTmuxServer(t, map[string]string{
		"SSH_CONNECTION": "198.51.100.2 22 203.0.113.7 51022",
		"SSH_CLIENT":     "203.0.113.7 51022 22",
		"SSH_TTY":        "/dev/pts/7",
	})
	globalBefore := showEnvironment(t, server.driver, "")
	setClientEnvironment(t, map[string]string{
		"DISPLAY":         ":0",
		"WAYLAND_DISPLAY": "wayland-client",
	})
	id := newEnvironmentID("envprofile")
	outFile := filepath.Join(server.dir, "profile-pane-env")
	if err := server.driver.Create(id, server.dir, "env > "+ShellQuote(outFile)+"; sleep 30", map[string]string{"DISPLAY": ":99"}, 0, 0); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { _ = server.driver.Kill(id) })

	want := map[string]string{"DISPLAY": ":99", "WAYLAND_DISPLAY": "wayland-client"}
	assertPaneEnvironment(t, waitForPaneEnvironment(t, server.driver, id, outFile), want, true)
	assertEnvironmentValue(t, server.driver, sessionName(id), "WAYLAND_DISPLAY", "WAYLAND_DISPLAY=wayland-client")
	for _, name := range clientSSHVariables {
		assertEnvironmentValue(t, server.driver, sessionName(id), name, "-"+name)
	}
	if got := showEnvironment(t, server.driver, ""); got != globalBefore {
		t.Errorf("global environment changed:\nbefore:\n%s\nafter:\n%s", globalBefore, got)
	}
}

func TestRunInPaneDroppedProfileDisplayKeepsClientDefault(t *testing.T) {
	server := startIsolatedTmuxServer(t, map[string]string{
		"SSH_CONNECTION": "198.51.100.2 22 203.0.113.7 51022",
		"SSH_CLIENT":     "203.0.113.7 51022 22",
		"SSH_TTY":        "/dev/pts/7",
	})
	setClientEnvironment(t, map[string]string{"DISPLAY": ":0"})
	id := newEnvironmentID("envredrop")
	if err := server.driver.Create(id, server.dir, "exec /bin/sh", map[string]string{"DISPLAY": ":99"}, 80, 24); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { _ = server.driver.Kill(id) })
	envFile := filepath.Join(server.dir, "rerun-drop-env")
	if err := server.driver.RunInPane(id, map[string]string{}, "env > "+ShellQuote(envFile)); err != nil {
		t.Fatalf("RunInPane: %v", err)
	}
	paneEnv := waitForPaneEnvironment(t, server.driver, id, envFile)
	assertPaneEnvironment(t, paneEnv, map[string]string{"DISPLAY": ":0"}, true)

	explicitFile := filepath.Join(server.dir, "rerun-explicit-env")
	if err := server.driver.RunInPane(id, map[string]string{"DISPLAY": ":77"}, "env > "+ShellQuote(explicitFile)); err != nil {
		t.Fatalf("RunInPane explicit: %v", err)
	}
	assertPaneEnvironment(t, waitForPaneEnvironment(t, server.driver, id, explicitFile), map[string]string{"DISPLAY": ":77"}, true)
}

func showUpdateEnvironment(t *testing.T, driver *Driver, session string) string {
	t.Helper()
	out, err := driver.run("show-options", "-t", session, "update-environment")
	if err != nil {
		t.Fatalf("show-options update-environment %s: %v", session, err)
	}
	return strings.TrimSpace(out)
}

func effectiveUpdateEnvironment(t *testing.T, driver *Driver, session string) []string {
	t.Helper()
	out, err := driver.run("show-options", "-A", "-v", "-t", session, "update-environment")
	if err != nil {
		t.Fatalf("show-options -A -v update-environment %s: %v", session, err)
	}
	return strings.Fields(out)
}

func showGlobalUpdateEnvironment(t *testing.T, driver *Driver) string {
	t.Helper()
	out, err := driver.run("show-options", "-g", "update-environment")
	if err != nil {
		t.Fatalf("show-options -g update-environment: %v", err)
	}
	return strings.TrimSpace(out)
}

func TestPrepareAttachStripsDisplayVariablesFromSessionUpdateEnvironment(t *testing.T) {
	server := startIsolatedTmuxServer(t, nil)
	setClientEnvironment(t, map[string]string{})
	all := append(append([]string{}, clientDisplayVariables...), "SSH_ASKPASS", "SSH_AUTH_SOCK", "SSH_AGENT_PID", "SSH_CONNECTION", "KRB5CCNAME", "WINDOWID")
	if _, err := server.driver.run("set-option", "-g", "update-environment", strings.Join(all, " ")); err != nil {
		t.Fatalf("set global update-environment: %v", err)
	}
	remaining, _ := displayFreeUpdateEnvironment(all)
	globalOptionBefore := showGlobalUpdateEnvironment(t, server.driver)
	globalEnvBefore := showEnvironment(t, server.driver, "")
	for _, id := range []string{"target", "other", "explicit", "emptylist", "displayonly"} {
		newRawSession(t, server.driver, sessionName(id), "sleep 60")
	}
	setEnvironmentValue(t, server.driver, sessionName("target"), "DISPLAY", ":0")
	setEnvironmentValue(t, server.driver, sessionName("other"), "DISPLAY", ":9")
	setEnvironmentValue(t, server.driver, sessionName("other"), "SSH_CONNECTION", "other-ssh")
	otherEnvBefore := showEnvironment(t, server.driver, sessionName("other"))
	otherOptionBefore := showUpdateEnvironment(t, server.driver, sessionName("other"))

	if err := server.driver.PrepareAttach("target"); err != nil {
		t.Fatalf("PrepareAttach: %v", err)
	}
	if got := effectiveUpdateEnvironment(t, server.driver, sessionName("target")); !slices.Equal(got, remaining) {
		t.Fatalf("effective update-environment = %v, want %v", got, remaining)
	}
	if got := showUpdateEnvironment(t, server.driver, sessionName("target")); !strings.HasPrefix(got, "update-environment") {
		t.Fatalf("session update-environment = %q, want an explicit session value", got)
	}
	repeatedBefore := showUpdateEnvironment(t, server.driver, sessionName("target"))
	if err := server.driver.PrepareAttach("target"); err != nil {
		t.Fatalf("second PrepareAttach: %v", err)
	}
	if got := showUpdateEnvironment(t, server.driver, sessionName("target")); got != repeatedBefore {
		t.Fatalf("repeated PrepareAttach changed update-environment:\nbefore:\n%s\nafter:\n%s", repeatedBefore, got)
	}

	if _, err := server.driver.run("set-option", "-t", sessionName("explicit"), "update-environment", "SSH_AUTH_SOCK DISPLAY"); err != nil {
		t.Fatalf("set explicit update-environment: %v", err)
	}
	if err := server.driver.PrepareAttach("explicit"); err != nil {
		t.Fatalf("PrepareAttach explicit: %v", err)
	}
	if got := effectiveUpdateEnvironment(t, server.driver, sessionName("explicit")); !slices.Equal(got, []string{"SSH_AUTH_SOCK"}) {
		t.Fatalf("explicit effective update-environment = %v, want [SSH_AUTH_SOCK]", got)
	}

	if _, err := server.driver.run("set-option", "-t", sessionName("emptylist"), "update-environment", ""); err != nil {
		t.Fatalf("set empty update-environment: %v", err)
	}
	if err := server.driver.PrepareAttach("emptylist"); err != nil {
		t.Fatalf("PrepareAttach emptylist: %v", err)
	}
	if got := showUpdateEnvironment(t, server.driver, sessionName("emptylist")); got != "update-environment" {
		t.Fatalf("explicit empty update-environment = %q, want explicit empty", got)
	}
	if got := effectiveUpdateEnvironment(t, server.driver, sessionName("emptylist")); len(got) != 0 {
		t.Fatalf("explicit empty effective update-environment = %v, want empty", got)
	}

	if _, err := server.driver.run("set-option", "-t", sessionName("displayonly"), "update-environment", "DISPLAY"); err != nil {
		t.Fatalf("set display-only update-environment: %v", err)
	}
	if err := server.driver.PrepareAttach("displayonly"); err != nil {
		t.Fatalf("PrepareAttach displayonly: %v", err)
	}
	if got := showUpdateEnvironment(t, server.driver, sessionName("displayonly")); got != "update-environment" {
		t.Fatalf("display-only update-environment = %q, want explicit empty", got)
	}
	if got := effectiveUpdateEnvironment(t, server.driver, sessionName("displayonly")); len(got) != 0 {
		t.Fatalf("display-only effective update-environment = %v, want empty", got)
	}

	if got := showGlobalUpdateEnvironment(t, server.driver); got != globalOptionBefore {
		t.Errorf("global update-environment changed:\nbefore:\n%s\nafter:\n%s", globalOptionBefore, got)
	}
	if got := showEnvironment(t, server.driver, ""); got != globalEnvBefore {
		t.Errorf("global environment changed:\nbefore:\n%s\nafter:\n%s", globalEnvBefore, got)
	}
	if got := showUpdateEnvironment(t, server.driver, sessionName("other")); got != otherOptionBefore {
		t.Errorf("other session update-environment changed:\nbefore: %q\nafter: %q", otherOptionBefore, got)
	}
	if got := showEnvironment(t, server.driver, sessionName("other")); got != otherEnvBefore {
		t.Errorf("other session environment changed:\nbefore:\n%s\nafter:\n%s", otherEnvBefore, got)
	}
}

func TestPrepareAttachKeepsDisplayVariablesAcrossRealAttach(t *testing.T) {
	server := startIsolatedTmuxServer(t, nil)
	setClientEnvironment(t, map[string]string{})
	all := append(append([]string{}, clientDisplayVariables...), "SSH_ASKPASS", "SSH_AUTH_SOCK", "SSH_AGENT_PID", "SSH_CONNECTION", "KRB5CCNAME", "WINDOWID")
	if _, err := server.driver.run("set-option", "-g", "update-environment", strings.Join(all, " ")); err != nil {
		t.Fatalf("set global update-environment: %v", err)
	}
	remaining, _ := displayFreeUpdateEnvironment(all)
	globalOptionBefore := showGlobalUpdateEnvironment(t, server.driver)
	globalEnvBefore := showEnvironment(t, server.driver, "")
	newRawSession(t, server.driver, sessionName("target"), "sleep 60")
	newRawSession(t, server.driver, sessionName("other"), "sleep 60")

	display := map[string]string{
		"DISPLAY":                  ":0",
		"XAUTHORITY":               "/orig/xauthority",
		"WAYLAND_DISPLAY":          "wayland-0",
		"XDG_RUNTIME_DIR":          "/run/user/1000",
		"DBUS_SESSION_BUS_ADDRESS": "unix:path=/run/user/1000/bus",
	}
	for name, value := range display {
		setEnvironmentValue(t, server.driver, sessionName("target"), name, value)
	}
	setEnvironmentValue(t, server.driver, sessionName("target"), "SSH_AUTH_SOCK", "/old/sock")
	setEnvironmentValue(t, server.driver, sessionName("target"), "KRB5CCNAME", "/old/cc")
	setEnvironmentValue(t, server.driver, sessionName("target"), "SSH_CONNECTION", "old-connection")
	setEnvironmentValue(t, server.driver, sessionName("other"), "DISPLAY", ":9")
	setEnvironmentValue(t, server.driver, sessionName("other"), "SSH_CONNECTION", "other-ssh")
	otherOptionBefore := showUpdateEnvironment(t, server.driver, sessionName("other"))
	otherEnvBefore := showEnvironment(t, server.driver, sessionName("other"))

	if err := server.driver.PrepareAttach("target"); err != nil {
		t.Fatalf("PrepareAttach: %v", err)
	}
	if got := effectiveUpdateEnvironment(t, server.driver, sessionName("target")); !slices.Equal(got, remaining) {
		t.Fatalf("effective update-environment = %v, want %v", got, remaining)
	}

	withControlAttach(t, server, sessionName("target"), map[string]string{
		"SSH_AUTH_SOCK": "/new/sock",
		"KRB5CCNAME":    "/new/cc",
	}, func() {
		if !testenv.WaitFor(5*time.Second, func() bool {
			return environmentLine(t, server.driver, sessionName("target"), "SSH_AUTH_SOCK") == "SSH_AUTH_SOCK=/new/sock"
		}) {
			t.Fatal("the control client did not refresh SSH_AUTH_SOCK")
		}
	})

	for name, value := range display {
		assertEnvironmentValue(t, server.driver, sessionName("target"), name, name+"="+value)
	}
	assertEnvironmentValue(t, server.driver, sessionName("target"), "SSH_AUTH_SOCK", "SSH_AUTH_SOCK=/new/sock")
	assertEnvironmentValue(t, server.driver, sessionName("target"), "KRB5CCNAME", "KRB5CCNAME=/new/cc")
	assertEnvironmentValue(t, server.driver, sessionName("target"), "SSH_CONNECTION", "-SSH_CONNECTION")
	if got := showGlobalUpdateEnvironment(t, server.driver); got != globalOptionBefore {
		t.Errorf("global update-environment changed:\nbefore:\n%s\nafter:\n%s", globalOptionBefore, got)
	}
	if got := showEnvironment(t, server.driver, ""); got != globalEnvBefore {
		t.Errorf("global environment changed:\nbefore:\n%s\nafter:\n%s", globalEnvBefore, got)
	}
	if got := showUpdateEnvironment(t, server.driver, sessionName("other")); got != otherOptionBefore {
		t.Errorf("other session update-environment changed:\nbefore: %q\nafter: %q", otherOptionBefore, got)
	}
	if got := showEnvironment(t, server.driver, sessionName("other")); got != otherEnvBefore {
		t.Errorf("other session environment changed:\nbefore:\n%s\nafter:\n%s", otherEnvBefore, got)
	}

	sshConnection := "203.0.113.7 51022 198.51.100.2 22"
	withControlAttach(t, server, sessionName("target"), map[string]string{"SSH_CONNECTION": sshConnection}, func() {
		if !testenv.WaitFor(5*time.Second, func() bool {
			return environmentLine(t, server.driver, sessionName("target"), "SSH_CONNECTION") == "SSH_CONNECTION="+sshConnection
		}) {
			t.Fatal("a real SSH attach did not refresh SSH_CONNECTION")
		}
	})
	assertEnvironmentValue(t, server.driver, sessionName("target"), "SSH_CONNECTION", "SSH_CONNECTION="+sshConnection)
	for name, value := range display {
		assertEnvironmentValue(t, server.driver, sessionName("target"), name, name+"="+value)
	}
	if got := showEnvironment(t, server.driver, sessionName("other")); got != otherEnvBefore {
		t.Errorf("other session environment changed after SSH attach:\nbefore:\n%s\nafter:\n%s", otherEnvBefore, got)
	}
}
