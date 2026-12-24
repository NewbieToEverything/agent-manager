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

func environmentValue(t *testing.T, driver *Driver, target, name string) string {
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
		t.Fatalf("tmux %v: %v", args, err)
	}
	return strings.TrimSpace(out)
}

func assertEnvironmentValue(t *testing.T, driver *Driver, target, name, want string) {
	t.Helper()
	if got := environmentValue(t, driver, target, name); got != want {
		t.Errorf("target %q %s = %q, want %q", target, name, got, want)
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

func assertPaneEnvironment(t *testing.T, paneEnv string, display map[string]string) {
	t.Helper()
	got := map[string]string{}
	for _, line := range strings.Split(paneEnv, "\n") {
		if name, value, ok := strings.Cut(line, "="); ok {
			got[name] = value
		}
	}
	for _, name := range clientSSHVariables {
		if _, ok := got[name]; ok {
			t.Errorf("new pane environment kept %s=%q", name, got[name])
		}
	}
	for name, want := range display {
		if got[name] != want {
			t.Errorf("new pane %s = %q, want %q", name, got[name], want)
		}
	}
}

func TestSyncEnvironmentFromLocalClient(t *testing.T) {
	server := startIsolatedTmuxServer(t, map[string]string{
		"SSH_CONNECTION": "198.51.100.2 22 203.0.113.7 51022",
		"SSH_CLIENT":     "203.0.113.7 51022 22",
		"SSH_TTY":        "/dev/pts/7",
	})
	display := map[string]string{
		"DISPLAY":                  ":42",
		"XAUTHORITY":               filepath.Join(server.dir, "xauthority"),
		"WAYLAND_DISPLAY":          "wayland-9",
		"XDG_RUNTIME_DIR":          server.runtimeDir,
		"DBUS_SESSION_BUS_ADDRESS": "unix:path=" + server.runtimeDir + "/bus",
	}
	setClientEnvironment(t, display)
	testenv.Must(t, server.driver.SyncEnvironment())

	for name, value := range display {
		assertEnvironmentValue(t, server.driver, "", name, name+"="+value)
		assertEnvironmentValue(t, server.driver, "am_anchor", name, name+"="+value)
	}
	for _, name := range clientSSHVariables {
		assertEnvironmentValue(t, server.driver, "", name, "-"+name)
		assertEnvironmentValue(t, server.driver, "am_anchor", name, "-"+name)
	}

	id := "envsync" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	outFile := filepath.Join(server.dir, "pane-env")
	if err := server.driver.Create(id, server.dir, "env > "+ShellQuote(outFile)+"; sleep 30", nil, 0, 0); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { _ = server.driver.Kill(id) })
	assertPaneEnvironment(t, waitForFile(t, server.driver, id, outFile), display)
}

func TestSyncEnvironmentKeepsRealSSHClient(t *testing.T) {
	server := startIsolatedTmuxServer(t, map[string]string{
		"SSH_CONNECTION": "198.51.100.2 22 203.0.113.7 51022",
		"SSH_CLIENT":     "203.0.113.7 51022 22",
		"SSH_TTY":        "/dev/pts/7",
	})
	client := map[string]string{
		"SSH_CONNECTION": "203.0.113.7 51022 198.51.100.2 22",
		"SSH_CLIENT":     "203.0.113.7 51022 22",
		"SSH_TTY":        "/dev/pts/11",
		"DISPLAY":        "localhost:10.0",
	}
	setClientEnvironment(t, client)
	testenv.Must(t, server.driver.SyncEnvironment())

	for name, value := range client {
		assertEnvironmentValue(t, server.driver, "", name, name+"="+value)
		assertEnvironmentValue(t, server.driver, "am_anchor", name, name+"="+value)
	}
	id := "envssh" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	outFile := filepath.Join(server.dir, "ssh-pane-env")
	if err := server.driver.Create(id, server.dir, "env > "+ShellQuote(outFile)+"; sleep 30", nil, 0, 0); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { _ = server.driver.Kill(id) })
	paneEnv := waitForFile(t, server.driver, id, outFile)
	for name, want := range client {
		if !strings.Contains(paneEnv, name+"="+want+"\n") {
			t.Errorf("new pane environment missing %s=%s:\n%s", name, want, paneEnv)
		}
	}
}

func TestSyncEnvironmentEmptyGraphicsPreserveServerValues(t *testing.T) {
	server := startIsolatedTmuxServer(t, nil)
	old := map[string]string{
		"DISPLAY":                  ":77",
		"XAUTHORITY":               filepath.Join(server.dir, "old-xauthority"),
		"WAYLAND_DISPLAY":          "wayland-old",
		"XDG_RUNTIME_DIR":          filepath.Join(server.dir, "old-runtime"),
		"DBUS_SESSION_BUS_ADDRESS": "unix:path=" + server.dir + "/old-bus",
	}
	for name, value := range old {
		setEnvironmentValue(t, server.driver, "", name, value)
		setEnvironmentValue(t, server.driver, "am_anchor", name, value)
	}
	setClientEnvironment(t, map[string]string{
		"DISPLAY":         ":42",
		"WAYLAND_DISPLAY": "wayland-new",
	})
	testenv.Must(t, server.driver.SyncEnvironment())

	updated := map[string]string{"DISPLAY": ":42", "WAYLAND_DISPLAY": "wayland-new"}
	for name, value := range old {
		want := value
		if next, ok := updated[name]; ok {
			want = next
		}
		assertEnvironmentValue(t, server.driver, "", name, name+"="+want)
		assertEnvironmentValue(t, server.driver, "am_anchor", name, name+"="+want)
	}
	for _, name := range clientSSHVariables {
		assertEnvironmentValue(t, server.driver, "", name, "-"+name)
		assertEnvironmentValue(t, server.driver, "am_anchor", name, "-"+name)
	}
}

func TestCreateSyncsClientEnvironmentBeforeLaunch(t *testing.T) {
	server := startIsolatedTmuxServer(t, map[string]string{
		"SSH_CONNECTION": "198.51.100.2 22 203.0.113.7 51022",
		"SSH_CLIENT":     "203.0.113.7 51022 22",
		"SSH_TTY":        "/dev/pts/7",
	})
	display := map[string]string{
		"DISPLAY":                  ":43",
		"XAUTHORITY":               filepath.Join(server.dir, "xauthority"),
		"WAYLAND_DISPLAY":          "wayland-10",
		"XDG_RUNTIME_DIR":          server.runtimeDir,
		"DBUS_SESSION_BUS_ADDRESS": "unix:path=" + server.runtimeDir + "/bus",
	}
	setClientEnvironment(t, display)
	id := "envcreate" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	outFile := filepath.Join(server.dir, "created-pane-env")
	if err := server.driver.Create(id, server.dir, "env > "+ShellQuote(outFile)+"; sleep 30", nil, 0, 0); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { _ = server.driver.Kill(id) })
	for name, value := range display {
		assertEnvironmentValue(t, server.driver, "", name, name+"="+value)
	}
	for _, name := range clientSSHVariables {
		assertEnvironmentValue(t, server.driver, "", name, "-"+name)
	}
	assertPaneEnvironment(t, waitForFile(t, server.driver, id, outFile), display)
}

func TestRunInPaneSyncsClientEnvironmentBeforeRelaunch(t *testing.T) {
	server := startIsolatedTmuxServer(t, nil)
	display := map[string]string{
		"DISPLAY":         ":44",
		"WAYLAND_DISPLAY": "wayland-11",
	}
	setClientEnvironment(t, display)
	id := "envrerun" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	if err := server.driver.Create(id, server.dir, "exec /bin/sh", nil, 80, 24); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { _ = server.driver.Kill(id) })
	setEnvironmentValue(t, server.driver, "", "DISPLAY", ":1")
	setEnvironmentValue(t, server.driver, "am_"+id, "DISPLAY", ":1")
	setEnvironmentValue(t, server.driver, "", "SSH_CONNECTION", "old-ssh")
	setEnvironmentValue(t, server.driver, "am_"+id, "SSH_CONNECTION", "old-ssh")

	marker := filepath.Join(server.dir, "rerun-marker")
	if err := server.driver.RunInPane(id, map[string]string{}, "printf reran > "+ShellQuote(marker)); err != nil {
		t.Fatalf("RunInPane: %v", err)
	}
	if got := waitForFile(t, server.driver, id, marker); got != "reran" {
		t.Fatalf("relaunch marker = %q, want reran", got)
	}
	assertEnvironmentValue(t, server.driver, "", "DISPLAY", "DISPLAY=:44")
	assertEnvironmentValue(t, server.driver, "am_"+id, "DISPLAY", "DISPLAY=:44")
	assertEnvironmentValue(t, server.driver, "", "SSH_CONNECTION", "-SSH_CONNECTION")
	assertEnvironmentValue(t, server.driver, "am_"+id, "SSH_CONNECTION", "-SSH_CONNECTION")
}

func TestSyncEnvironmentWithoutServer(t *testing.T) {
	driver, err := NewWithSocket(testSocket + "envmissing")
	testenv.Must(t, err)
	setClientEnvironment(t, map[string]string{"DISPLAY": ":42"})
	if err := driver.SyncEnvironment(); err != nil {
		t.Fatalf("SyncEnvironment without a server: %v", err)
	}
}

func TestClientEnvironmentCommandsUseExpectedFlags(t *testing.T) {
	setClientEnvironment(t, map[string]string{"DISPLAY": ":42"})
	global := clientEnvironmentCommands("")
	for _, name := range clientSSHVariables {
		if !hasEnvironmentCommand(global, "set-environment", "-gr", name) {
			t.Fatalf("local global commands = %v, want set-environment -gr %s", global, name)
		}
	}
	session := clientEnvironmentCommands("am_target")
	for _, name := range clientSSHVariables {
		if !hasEnvironmentCommand(session, "set-environment", "-t", "am_target", "-r", name) {
			t.Fatalf("local session commands = %v, want set-environment -t am_target -r %s", session, name)
		}
	}

	setClientEnvironment(t, map[string]string{
		"SSH_CONNECTION": "203.0.113.7 51022 198.51.100.2 22",
		"SSH_CLIENT":     "203.0.113.7 51022 22",
		"SSH_TTY":        "/dev/pts/11",
	})
	remoteGlobal := clientEnvironmentCommands("")
	if !hasEnvironmentCommand(remoteGlobal, "set-environment", "-g", "SSH_CONNECTION", "203.0.113.7 51022 198.51.100.2 22") {
		t.Fatalf("SSH global commands = %v, want the SSH_CONNECTION value", remoteGlobal)
	}
	for _, command := range remoteGlobal {
		if slices.Contains(command, "-gr") || slices.Contains(command, "-r") {
			t.Fatalf("SSH global command marked SSH variable removed: %v", command)
		}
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

func TestSyncEnvironmentForSessionOnlyTouchesTargetSession(t *testing.T) {
	server := startIsolatedTmuxServer(t, nil)
	setEnvironmentValue(t, server.driver, "am_anchor", "DISPLAY", ":1")
	if _, err := server.driver.run("new-session", "-d", "-s", "am_target", "sleep 60"); err != nil {
		t.Fatalf("new target session: %v", err)
	}
	t.Cleanup(func() { _, _ = server.driver.run("kill-session", "-t", "am_target") })
	setEnvironmentValue(t, server.driver, "am_target", "DISPLAY", ":1")
	setEnvironmentValue(t, server.driver, "am_anchor", "SSH_CONNECTION", "old-ssh")
	setEnvironmentValue(t, server.driver, "am_target", "SSH_CONNECTION", "old-ssh")
	setClientEnvironment(t, map[string]string{"DISPLAY": ":42"})
	testenv.Must(t, server.driver.syncEnvironmentForSession("target"))

	assertEnvironmentValue(t, server.driver, "", "DISPLAY", "DISPLAY=:42")
	assertEnvironmentValue(t, server.driver, "am_target", "DISPLAY", "DISPLAY=:42")
	assertEnvironmentValue(t, server.driver, "am_target", "SSH_CONNECTION", "-SSH_CONNECTION")
	assertEnvironmentValue(t, server.driver, "am_anchor", "DISPLAY", "DISPLAY=:1")
	assertEnvironmentValue(t, server.driver, "am_anchor", "SSH_CONNECTION", "SSH_CONNECTION=old-ssh")
}

func stubEnvironmentDriver(t *testing.T, server *isolatedTmuxServer, body string) *Driver {
	t.Helper()
	real, err := exec.LookPath(Binary)
	testenv.Must(t, err)
	stub := filepath.Join(server.dir, "tmux-env-stub")
	script := "#!/bin/sh\nREAL=" + ShellQuote(real) + "\n" + body
	testenv.Must(t, os.WriteFile(stub, []byte(script), 0o700))
	return &Driver{bin: stub, socket: server.socket}
}

func TestSyncEnvironmentSkipsSessionVanishedAfterEnumeration(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	server := startIsolatedTmuxServer(t, nil)
	if _, err := server.driver.run("new-session", "-d", "-s", "am_target", "sleep 60"); err != nil {
		t.Fatalf("new target session: %v", err)
	}
	driver := stubEnvironmentDriver(t, server, `case "$*" in
*list-sessions*)
  "$REAL" "$@"
  status=$?
  printf 'am_vanished\n'
  exit $status
  ;;
esac
for arg in "$@"; do
  if [ "$arg" = "am_vanished" ]; then
    echo "can't find session: am_vanished" >&2
    exit 1
  fi
done
exec "$REAL" "$@"
`)
	setClientEnvironment(t, map[string]string{"DISPLAY": ":43"})
	if err := driver.SyncEnvironment(); err != nil {
		t.Fatalf("SyncEnvironment with a session vanished after enumeration: %v", err)
	}
	for _, target := range []string{"", "am_anchor", "am_target"} {
		assertEnvironmentValue(t, driver, target, "DISPLAY", "DISPLAY=:43")
		assertEnvironmentValue(t, driver, target, "SSH_CONNECTION", "-SSH_CONNECTION")
	}
}

func TestSyncEnvironmentPropagatesNonSessionError(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	server := startIsolatedTmuxServer(t, nil)
	driver := stubEnvironmentDriver(t, server, `for arg in "$@"; do
  if [ "$arg" = "set-environment" ]; then
    for target in "$@"; do
      if [ "$target" = "am_anchor" ]; then
        echo "permission denied" >&2
        exit 1
      fi
    done
  fi
done
exec "$REAL" "$@"
`)
	setClientEnvironment(t, map[string]string{"DISPLAY": ":43"})
	err := driver.SyncEnvironment()
	if err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("SyncEnvironment error = %v, want the real synchronization failure", err)
	}
}

func TestClientEnvironmentCommandsEscapeTrailingSemicolon(t *testing.T) {
	setClientEnvironment(t, map[string]string{"XAUTHORITY": "/tmp/auth;"})
	global := clientEnvironmentCommands("")
	if !hasEnvironmentCommand(global, "set-environment", "-g", "XAUTHORITY", `/tmp/auth\;`) {
		t.Fatalf("global commands = %v, want escaped XAUTHORITY value", global)
	}
	session := clientEnvironmentCommands("am_target")
	if !hasEnvironmentCommand(session, "set-environment", "-t", "am_target", "XAUTHORITY", `/tmp/auth\;`) {
		t.Fatalf("session commands = %v, want escaped XAUTHORITY value", session)
	}
}

func TestSyncEnvironmentPreservesTrailingSemicolon(t *testing.T) {
	server := startIsolatedTmuxServer(t, nil)
	setClientEnvironment(t, map[string]string{
		"DISPLAY":    ":42",
		"XAUTHORITY": "/tmp/auth;",
	})
	testenv.Must(t, server.driver.SyncEnvironment())
	for _, target := range []string{"", "am_anchor"} {
		assertEnvironmentValue(t, server.driver, target, "XAUTHORITY", "XAUTHORITY=/tmp/auth;")
		assertEnvironmentValue(t, server.driver, target, "DISPLAY", "DISPLAY=:42")
		assertEnvironmentValue(t, server.driver, target, "SSH_CONNECTION", "-SSH_CONNECTION")
	}
}
