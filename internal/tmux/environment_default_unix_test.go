//go:build !windows

package tmux

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func displayReportFormat(extra string) string {
	fields := []string{
		`"$DISPLAY"`, `"$XAUTHORITY"`, `"$WAYLAND_DISPLAY"`, `"$XDG_RUNTIME_DIR"`, `"$DBUS_SESSION_BUS_ADDRESS"`,
		`"${SSH_CONNECTION-unset}"`, `"${SSH_CLIENT-unset}"`, `"${SSH_TTY-unset}"`,
	}
	if extra != "" {
		fields = append([]string{extra}, fields...)
	}
	placeholders := make([]string, len(fields))
	for i := range placeholders {
		placeholders[i] = "%s"
	}
	return "printf '" + strings.Join(placeholders, "|") + "\\n' " + strings.Join(fields, " ")
}

func expectedDisplayReport(display map[string]string) string {
	return strings.Join([]string{
		display["DISPLAY"], display["XAUTHORITY"], display["WAYLAND_DISPLAY"], display["XDG_RUNTIME_DIR"], display["DBUS_SESSION_BUS_ADDRESS"],
		"unset", "unset", "unset",
	}, "|")
}

func testDisplayEnvironment(server *isolatedTmuxServer) map[string]string {
	return map[string]string{
		"DISPLAY":                  ":44",
		"XAUTHORITY":               filepath.Join(server.dir, "xauthority"),
		"WAYLAND_DISPLAY":          "wayland-client",
		"XDG_RUNTIME_DIR":          filepath.Join(server.dir, "run"),
		"DBUS_SESSION_BUS_ADDRESS": "unix:path=" + filepath.Join(server.dir, "bus"),
	}
}

func assertSessionEnvironmentSynced(t *testing.T, driver *Driver, id string, display map[string]string) {
	t.Helper()
	for name, value := range display {
		assertEnvironmentValue(t, driver, sessionName(id), name, name+"="+value)
	}
	for _, name := range clientSSHVariables {
		assertEnvironmentValue(t, driver, sessionName(id), name, "-"+name)
	}
}

func waitForLaunchScriptGone(t *testing.T, id string) {
	t.Helper()
	if !testenv.WaitFor(3*time.Second, func() bool {
		_, err := os.Stat(launchScriptPath(id))
		return os.IsNotExist(err)
	}) {
		t.Fatal("launch script left behind")
	}
}

// An empty command and empty profile runs default-command once, with the
// client display environment and stale SSH markers already settled.
func TestCreateDefaultCommandRunsOnceWithSyncedEnvironment(t *testing.T) {
	server := startIsolatedTmuxServer(t, map[string]string{
		"SSH_CONNECTION": "198.51.100.2 22 203.0.113.7 51022",
		"SSH_CLIENT":     "203.0.113.7 51022 22",
		"SSH_TTY":        "/dev/pts/7",
	})
	setClientEnvironment(t, map[string]string{})
	newRawSession(t, server.driver, "am_other", "sleep 60")
	setEnvironmentValue(t, server.driver, "am_other", "DISPLAY", ":9")
	setEnvironmentValue(t, server.driver, "am_other", "SSH_CONNECTION", "other-ssh")
	otherBefore := showEnvironment(t, server.driver, "am_other")
	globalBefore := showEnvironment(t, server.driver, "")

	count := filepath.Join(server.dir, "default-command-count")
	report := filepath.Join(server.dir, "default-command-report")
	command := displayReportFormat("") + ` >> ` + ShellQuote(report) + `; printf x >> ` + ShellQuote(count) + `; exec /bin/sh`
	if _, err := server.driver.run("set-option", "-g", "default-command", command); err != nil {
		t.Fatalf("set default-command: %v", err)
	}
	display := testDisplayEnvironment(server)
	setClientEnvironment(t, display)

	id := newEnvironmentID("envdc")
	if err := server.driver.Create(id, server.dir, "", nil, 0, 0); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { _ = server.driver.Kill(id) })

	gotReport := waitForFile(t, server.driver, id, report)
	waitForFile(t, server.driver, id, count)
	time.Sleep(200 * time.Millisecond)

	countData, err := os.ReadFile(count)
	testenv.Must(t, err)
	if string(countData) != "x" {
		t.Fatalf("default-command ran %d time(s): %q, want once", len(countData), countData)
	}
	lines := strings.Split(strings.TrimSpace(gotReport), "\n")
	if len(lines) != 1 || lines[0] != expectedDisplayReport(display) {
		t.Fatalf("default-command first environment = %q, want one line %q", gotReport, expectedDisplayReport(display))
	}
	assertSessionEnvironmentSynced(t, server.driver, id, display)
	if got := showEnvironment(t, server.driver, ""); got != globalBefore {
		t.Errorf("global environment changed:\nbefore:\n%s\nafter:\n%s", globalBefore, got)
	}
	if got := showEnvironment(t, server.driver, "am_other"); got != otherBefore {
		t.Errorf("other session environment changed:\nbefore:\n%s\nafter:\n%s", otherBefore, got)
	}
	waitForLaunchScriptGone(t, id)
}

// An empty command and empty profile starts the default-shell login profile
// once, as a login shell, with the synced environment already visible.
func TestCreateDefaultShellLoginProfileRunsOnceWithSyncedEnvironment(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not installed")
	}
	if abs, err := filepath.Abs(bash); err == nil {
		bash = abs
	}
	server := startIsolatedTmuxServer(t, map[string]string{
		"SSH_CONNECTION": "198.51.100.2 22 203.0.113.7 51022",
		"SSH_CLIENT":     "203.0.113.7 51022 22",
		"SSH_TTY":        "/dev/pts/7",
	})
	if _, err := server.driver.run("set-option", "-g", "default-shell", bash); err != nil {
		t.Fatalf("set default-shell: %v", err)
	}
	count := filepath.Join(server.dir, "login-profile-count")
	report := filepath.Join(server.dir, "login-profile-report")
	profile := "printf x >> " + ShellQuote(count) + "\n" +
		displayReportFormat(`"$0|$(shopt -q login_shell && printf 'login=yes' || printf 'login=no')"`) + ` >> ` + ShellQuote(report) + "\n"
	testenv.Must(t, os.WriteFile(filepath.Join(server.dir, "home", ".bash_profile"), []byte(profile), 0o600))

	setClientEnvironment(t, map[string]string{})
	newRawSession(t, server.driver, "am_other", "sleep 60")
	setEnvironmentValue(t, server.driver, "am_other", "DISPLAY", ":9")
	setEnvironmentValue(t, server.driver, "am_other", "SSH_CONNECTION", "other-ssh")
	otherBefore := showEnvironment(t, server.driver, "am_other")
	globalBefore := showEnvironment(t, server.driver, "")
	display := testDisplayEnvironment(server)
	setClientEnvironment(t, display)

	id := newEnvironmentID("envlogin")
	if err := server.driver.Create(id, server.dir, "", nil, 0, 0); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { _ = server.driver.Kill(id) })

	gotReport := waitForFile(t, server.driver, id, report)
	waitForFile(t, server.driver, id, count)
	time.Sleep(200 * time.Millisecond)

	countData, err := os.ReadFile(count)
	testenv.Must(t, err)
	if string(countData) != "x" {
		t.Fatalf("login profile ran %d time(s): %q, want once", len(countData), countData)
	}
	want := "-" + filepath.Base(bash) + "|login=yes|" + expectedDisplayReport(display)
	lines := strings.Split(strings.TrimSpace(gotReport), "\n")
	if len(lines) != 1 || lines[0] != want {
		t.Fatalf("login profile first environment = %q, want one line %q", gotReport, want)
	}
	if !testenv.WaitFor(3*time.Second, func() bool {
		command, err := server.driver.Display(id, "#{pane_current_command}")
		return err == nil && strings.TrimSpace(command) == filepath.Base(bash)
	}) {
		pane, _ := server.driver.CapturePane(id)
		t.Fatalf("pane never became login %s:\n%s", filepath.Base(bash), pane)
	}
	assertSessionEnvironmentSynced(t, server.driver, id, display)
	if got := showEnvironment(t, server.driver, ""); got != globalBefore {
		t.Errorf("global environment changed:\nbefore:\n%s\nafter:\n%s", globalBefore, got)
	}
	if got := showEnvironment(t, server.driver, "am_other"); got != otherBefore {
		t.Errorf("other session environment changed:\nbefore:\n%s\nafter:\n%s", otherBefore, got)
	}
	waitForLaunchScriptGone(t, id)
}

// A cold server's default-command is read from the server started for this
// Create, not queried before one exists.
func TestCreateEmptyCommandReadsDefaultCommandOnColdServer(t *testing.T) {
	if _, err := exec.LookPath(Binary); err != nil {
		t.Skip(Binary + " not installed")
	}
	dir, err := os.MkdirTemp("/tmp", "amcold-")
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
	t.Cleanup(func() {
		cmd := exec.Command(Binary, SocketArgs("cold", "kill-server")...)
		_ = cmd.Run()
	})

	server := &isolatedTmuxServer{dir: dir, socket: "cold", runtimeDir: runtimeDir}
	display := testDisplayEnvironment(server)
	setClientEnvironment(t, display)
	count := filepath.Join(dir, "cold-count")
	report := filepath.Join(dir, "cold-report")
	helper := filepath.Join(dir, "default-command.sh")
	body := "#!/bin/sh\n" + displayReportFormat("") + " >> " + ShellQuote(report) + "\n" +
		"printf x >> " + ShellQuote(count) + "\nexec /bin/sh\n"
	testenv.Must(t, os.WriteFile(helper, []byte(body), 0o700))
	conf := filepath.Join(dir, "tmux.conf")
	testenv.Must(t, os.WriteFile(conf, []byte("set-option -g default-command "+helper+"\n"), 0o600))
	oldConfig := ConfigFile
	ConfigFile = conf
	t.Cleanup(func() { ConfigFile = oldConfig })

	driver, err := NewWithSocket("cold")
	testenv.Must(t, err)
	id := newEnvironmentID("cold")
	if err := driver.Create(id, dir, "", nil, 0, 0); err != nil {
		t.Fatalf("Create on cold server: %v", err)
	}
	t.Cleanup(func() { _ = driver.Kill(id) })

	gotReport := waitForFile(t, driver, id, report)
	waitForFile(t, driver, id, count)
	time.Sleep(200 * time.Millisecond)
	countData, err := os.ReadFile(count)
	testenv.Must(t, err)
	if string(countData) != "x" {
		t.Fatalf("cold default-command ran %d time(s): %q, want once", len(countData), countData)
	}
	lines := strings.Split(strings.TrimSpace(gotReport), "\n")
	if len(lines) != 1 || lines[0] != expectedDisplayReport(display) {
		t.Fatalf("cold default-command first environment = %q, want one line %q", gotReport, expectedDisplayReport(display))
	}
	assertSessionEnvironmentSynced(t, driver, id, display)
	waitForLaunchScriptGone(t, id)
}

// An empty command terminal still carries the pane theme's COLORFGBG.
func TestCreateEmptyCommandExportsThemeColorFgBg(t *testing.T) {
	driver := requireTmux(t)
	t.Cleanup(func() { clearPaneTheme(t) })
	driver.PublishPaneTheme(PaneTheme{Foreground: "#cdd6f4", Background: "#1e1e2e", ColorFgBg: "15;0"})

	id := "emptyfgbg" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	if err := driver.Create(id, paneDir(), "", nil, 0, 0); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { _ = driver.Kill(id) })
	marker := filepath.Join(t.TempDir(), "fgbg")
	if err := driver.SendKeys(id, "printf '%s' \"$COLORFGBG\" > "+ShellQuote(marker), "Enter"); err != nil {
		t.Fatalf("SendKeys: %v", err)
	}
	if got := waitForFile(t, driver, id, marker); got != "15;0" {
		t.Fatalf("empty-command pane COLORFGBG = %q, want %q", got, "15;0")
	}
}

// A failed Create removes its launch script before returning.
func TestCreateRemovesLaunchScriptWhenStartFails(t *testing.T) {
	dir := t.TempDir()
	stub := filepath.Join(dir, "tmux")
	testenv.Must(t, os.WriteFile(stub, []byte("#!/bin/sh\necho start failed >&2\nexit 1\n"), 0o700))
	driver := &Driver{bin: stub, socket: testSocket}
	id := "startfail"
	if err := driver.Create(id, dir, "", nil, 0, 0); err == nil {
		t.Fatal("Create succeeded with a failing multiplexer")
	}
	if _, err := os.Stat(launchScriptPath(id)); !os.IsNotExist(err) {
		t.Fatalf("launch script left behind after failed Create: %v", err)
	}
}
