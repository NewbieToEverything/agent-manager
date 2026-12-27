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

func writeBashEnvCounter(t *testing.T, dir, count string) string {
	t.Helper()
	path := filepath.Join(dir, "bash-env")
	testenv.Must(t, os.WriteFile(path, []byte("printf x >> "+ShellQuote(count)+"\n"), 0o600))
	return path
}

func readFileIfPresent(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return ""
	}
	testenv.Must(t, err)
	return string(data)
}

// newRawSessionWithSh keeps an unrelated session alive without running the
// server's default-shell, so it never sources the test's BASH_ENV hook.
func newRawSessionWithSh(t *testing.T, driver *Driver, name, command string) {
	t.Helper()
	sh, err := exec.LookPath("sh")
	testenv.Must(t, err)
	if abs, err := filepath.Abs(sh); err == nil {
		sh = abs
	}
	if _, err := driver.run("new-session", "-d", "-s", name, sh, "-c", command); err != nil {
		t.Fatalf("new-session %s: %v", name, err)
	}
	t.Cleanup(func() { _, _ = driver.run("kill-session", "-t", name) })
}

// An empty-command terminal with a default-command sources the user's
// BASH_ENV once in the target shell, as plain tmux does, not once in a
// wrapping shell and once in the helper or target.
func TestCreateDefaultCommandReadsBashEnvOnce(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not installed")
	}
	if abs, err := filepath.Abs(bash); err == nil {
		bash = abs
	}
	hooks := t.TempDir()
	bashEnvCount := filepath.Join(hooks, "bash-env-count")
	bashEnv := writeBashEnvCounter(t, hooks, bashEnvCount)
	// SSH_CLIENT is left out of the server environment: some bash builds
	// skip BASH_ENV when it is set, which would hide a wrapping shell's
	// extra source. The W03 tests cover all three SSH markers, and this
	// test still clears SSH_CONNECTION and SSH_TTY before the target shell.
	server := startIsolatedTmuxServer(t, map[string]string{
		"SSH_CONNECTION": "198.51.100.2 22 203.0.113.7 51022",
		"SSH_TTY":        "/dev/pts/7",
		"BASH_ENV":       bashEnv,
	})
	server.driver.PublishPaneTheme(PaneTheme{Foreground: "#cdd6f4", Background: "#1e1e2e", ColorFgBg: "15;0"})
	testenv.Must(t, server.driver.PushPaneTheme())
	if _, err := server.driver.run("set-option", "-g", "default-shell", bash); err != nil {
		t.Fatalf("set default-shell: %v", err)
	}
	count := filepath.Join(server.dir, "default-command-count")
	report := filepath.Join(server.dir, "default-command-report")
	command := displayReportFormat(`"$0|${BASH_ENV+set}|$COLORFGBG"`) + ` >> ` + ShellQuote(report) +
		`; printf x >> ` + ShellQuote(count) + `; exec /bin/sh`
	if _, err := server.driver.run("set-option", "-g", "default-command", command); err != nil {
		t.Fatalf("set default-command: %v", err)
	}
	setClientEnvironment(t, map[string]string{})
	newRawSessionWithSh(t, server.driver, "am_other", "sleep 60")
	setEnvironmentValue(t, server.driver, "am_other", "DISPLAY", ":9")
	setEnvironmentValue(t, server.driver, "am_other", "SSH_CONNECTION", "other-ssh")
	otherBefore := showEnvironment(t, server.driver, "am_other")
	globalBefore := showEnvironment(t, server.driver, "")
	display := testDisplayEnvironment(server)
	setClientEnvironment(t, display)

	id := newEnvironmentID("envdcenv")
	if err := server.driver.Create(id, server.dir, "", nil, 0, 0); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { _ = server.driver.Kill(id) })

	gotReport := waitForFile(t, server.driver, id, report)
	waitForFile(t, server.driver, id, count)
	waitForFile(t, server.driver, id, bashEnvCount)
	time.Sleep(200 * time.Millisecond)

	if got := readFileIfPresent(t, bashEnvCount); got != "x" {
		t.Fatalf("BASH_ENV ran %d time(s): %q, want once", len(got), got)
	}
	if got := readFileIfPresent(t, count); got != "x" {
		t.Fatalf("default-command ran %d time(s): %q, want once", len(got), got)
	}
	want := filepath.Base(bash) + "|set|15;0|" + expectedDisplayReport(display)
	lines := strings.Split(strings.TrimSpace(gotReport), "\n")
	if len(lines) != 1 || lines[0] != want {
		t.Fatalf("default-command first environment = %q, want one line %q", gotReport, want)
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

// An empty-command terminal without a default-command starts the login shell
// without sourcing BASH_ENV, while the login profile runs once with the login
// argv0 and the synced environment.
func TestCreateDefaultShellLoginSkipsBashEnv(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not installed")
	}
	if abs, err := filepath.Abs(bash); err == nil {
		bash = abs
	}
	hooks := t.TempDir()
	bashEnvCount := filepath.Join(hooks, "bash-env-count")
	bashEnv := writeBashEnvCounter(t, hooks, bashEnvCount)
	// Leave SSH_CLIENT out of the server environment so a bash build that
	// skips BASH_ENV with it set cannot hide the login wrapper's extra
	// source.
	server := startIsolatedTmuxServer(t, map[string]string{
		"SSH_CONNECTION": "198.51.100.2 22 203.0.113.7 51022",
		"SSH_TTY":        "/dev/pts/7",
		"BASH_ENV":       bashEnv,
	})
	server.driver.PublishPaneTheme(PaneTheme{Foreground: "#cdd6f4", Background: "#1e1e2e", ColorFgBg: "15;0"})
	testenv.Must(t, server.driver.PushPaneTheme())
	if _, err := server.driver.run("set-option", "-g", "default-shell", bash); err != nil {
		t.Fatalf("set default-shell: %v", err)
	}
	count := filepath.Join(server.dir, "login-profile-count")
	report := filepath.Join(server.dir, "login-profile-report")
	profile := "printf x >> " + ShellQuote(count) + "\n" +
		displayReportFormat(`"$0|$(shopt -q login_shell && printf 'login=yes' || printf 'login=no')|${BASH_ENV+set}|$COLORFGBG"`) + ` >> ` + ShellQuote(report) + "\n"
	testenv.Must(t, os.WriteFile(filepath.Join(server.dir, "home", ".bash_profile"), []byte(profile), 0o600))

	setClientEnvironment(t, map[string]string{})
	newRawSessionWithSh(t, server.driver, "am_other", "sleep 60")
	setEnvironmentValue(t, server.driver, "am_other", "DISPLAY", ":9")
	setEnvironmentValue(t, server.driver, "am_other", "SSH_CONNECTION", "other-ssh")
	otherBefore := showEnvironment(t, server.driver, "am_other")
	globalBefore := showEnvironment(t, server.driver, "")
	display := testDisplayEnvironment(server)
	setClientEnvironment(t, display)

	id := newEnvironmentID("envloginenv")
	if err := server.driver.Create(id, server.dir, "", nil, 0, 0); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { _ = server.driver.Kill(id) })

	gotReport := waitForFile(t, server.driver, id, report)
	waitForFile(t, server.driver, id, count)
	time.Sleep(200 * time.Millisecond)

	if got := readFileIfPresent(t, bashEnvCount); got != "" {
		t.Fatalf("login shell ran BASH_ENV %d time(s): %q, want 0", len(got), got)
	}
	if got := readFileIfPresent(t, count); got != "x" {
		t.Fatalf("login profile ran %d time(s): %q, want once", len(got), got)
	}
	want := "-" + filepath.Base(bash) + "|login=yes|set|15;0|" + expectedDisplayReport(display)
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

// A default-command shell sees the same $0 as plain tmux: the shell's
// basename, not its absolute path.
func TestCreateDefaultCommandMatchesTmuxArgv0(t *testing.T) {
	for _, name := range []string{"bash", "sh"} {
		t.Run(name, func(t *testing.T) {
			shell, err := exec.LookPath(name)
			if err != nil {
				t.Skipf("%s not installed", name)
			}
			if abs, err := filepath.Abs(shell); err == nil {
				shell = abs
			}
			server := startIsolatedTmuxServer(t, nil)
			if _, err := server.driver.run("set-option", "-g", "default-shell", shell); err != nil {
				t.Fatalf("set default-shell: %v", err)
			}
			probe := func(out string) string {
				return "printf '%s\\n' \"$0\" > " + ShellQuote(out) + "; exec /bin/sh"
			}
			plain := filepath.Join(server.dir, "plain-argv0")
			if _, err := server.driver.run("set-option", "-g", "default-command", probe(plain)); err != nil {
				t.Fatalf("set plain default-command: %v", err)
			}
			if _, err := server.driver.run("new-session", "-d", "-s", "am_plain"); err != nil {
				t.Fatalf("plain new-session: %v", err)
			}
			t.Cleanup(func() { _, _ = server.driver.run("kill-session", "-t", "am_plain") })
			gotPlain := strings.TrimSpace(waitForFile(t, server.driver, "plain", plain))

			created := filepath.Join(server.dir, "create-argv0")
			if _, err := server.driver.run("set-option", "-g", "default-command", probe(created)); err != nil {
				t.Fatalf("set Create default-command: %v", err)
			}
			setClientEnvironment(t, map[string]string{})
			id := newEnvironmentID("envargv0")
			if err := server.driver.Create(id, server.dir, "", nil, 0, 0); err != nil {
				t.Fatalf("Create: %v", err)
			}
			t.Cleanup(func() { _ = server.driver.Kill(id) })
			gotCreate := strings.TrimSpace(waitForFile(t, server.driver, id, created))

			if gotPlain != filepath.Base(shell) {
				t.Fatalf("plain tmux default-command $0 = %q, want %q", gotPlain, filepath.Base(shell))
			}
			if gotCreate != gotPlain {
				t.Fatalf("Create default-command $0 = %q, plain tmux = %q", gotCreate, gotPlain)
			}
		})
	}
}

// The generated launch script preserves BASH_ENV exactly as it found it for
// the target shell: unset stays unset, set empty stays empty, and a file is
// sourced once by the target shell, not by the helper.
func TestLaunchScriptRestoresBashEnvForTargetShell(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not installed")
	}
	if abs, err := filepath.Abs(bash); err == nil {
		bash = abs
	}
	setClientEnvironment(t, map[string]string{})
	for _, tc := range []struct {
		name      string
		kind      string
		wantCount string
		wantSet   string
		wantValue string
	}{
		{name: "unset", kind: "unset", wantCount: "c", wantSet: "", wantValue: "unset"},
		{name: "empty", kind: "empty", wantCount: "c", wantSet: "set", wantValue: ""},
		{name: "file", kind: "file", wantCount: "ec", wantSet: "set"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			count := filepath.Join(dir, "count")
			report := filepath.Join(dir, "report")
			bashEnvFile := filepath.Join(dir, "bash-env")
			testenv.Must(t, os.WriteFile(bashEnvFile, []byte("printf e >> "+ShellQuote(count)+"\n"), 0o600))
			var bashEnv *string
			wantValue := tc.wantValue
			switch tc.kind {
			case "empty":
				empty := ""
				bashEnv = &empty
			case "file":
				bashEnv = &bashEnvFile
				wantValue = bashEnvFile
			}
			defaultCommand := "printf '%s|%s\\n' \"${BASH_ENV+set}\" \"${BASH_ENV-unset}\" > " + ShellQuote(report) +
				"; printf c >> " + ShellQuote(count) + "; exec /bin/sh"
			fakeTmux := filepath.Join(dir, "tmux")
			testenv.Must(t, os.WriteFile(fakeTmux, []byte("#!/bin/sh\nprintf '%s\\n' "+ShellQuote(defaultCommand)+"\n"), 0o700))
			scriptPath := filepath.Join(dir, "launch.sh")
			script := launchScript("rm", []string{fakeTmux, "show-options", "-A", "-v", "-t", "am_argv0test", "default-command"}, nil, "", "", true)
			testenv.Must(t, os.WriteFile(scriptPath, []byte(script), 0o700))

			env := environmentWith(map[string]string{"SHELL": bash})
			filtered := env[:0]
			for _, entry := range env {
				if !strings.HasPrefix(entry, "BASH_ENV=") {
					filtered = append(filtered, entry)
				}
			}
			env = filtered
			if bashEnv != nil {
				env = append(env, "BASH_ENV="+*bashEnv)
			}
			cmd := exec.Command("/bin/sh", scriptPath)
			cmd.Env = env
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("launch script: %v: %s", err, out)
			}
			if got := readFileIfPresent(t, report); got != tc.wantSet+"|"+wantValue+"\n" {
				t.Fatalf("target shell saw BASH_ENV %q, want set=%q value=%q", got, tc.wantSet, wantValue)
			}
			if got := readFileIfPresent(t, count); got != tc.wantCount {
				t.Fatalf("startup counts = %q, want %q", got, tc.wantCount)
			}
		})
	}
}

// tmux turns the script's resolved path into argv words without splitting on
// spaces, so a temp directory with a space still runs the launch script.
func TestCreateRunsLaunchScriptFromPathWithSpace(t *testing.T) {
	server := startIsolatedTmuxServer(t, nil)
	spaced := filepath.Join(server.dir, "script dir")
	testenv.Must(t, os.Mkdir(spaced, 0o700))
	t.Setenv("TMPDIR", spaced)
	marker := filepath.Join(server.dir, "space-marker")
	id := newEnvironmentID("envspace")
	if err := server.driver.Create(id, server.dir, "printf ok > "+ShellQuote(marker), nil, 0, 0); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { _ = server.driver.Kill(id) })
	if got := waitForFile(t, server.driver, id, marker); got != "ok" {
		t.Fatalf("launch script in spaced path wrote %q, want %q", got, "ok")
	}
	waitForLaunchScriptGone(t, id)
}

func TestLaunchScriptQueriesDefaultCommandOnDriverSocket(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	driver := &Driver{bin: "/opt/tmux bin/tmux", socket: "amsock"}
	id := "sockquery"
	path, err := driver.writeLaunchScript(id, nil, "", "")
	testenv.Must(t, err)
	t.Cleanup(func() { _ = os.Remove(path) })
	script, err := os.ReadFile(path)
	testenv.Must(t, err)
	want := ShellQuote(driver.bin) + " " + ShellQuote("-L") + " " + ShellQuote(driver.socket) + " "
	if !strings.Contains(string(script), want) {
		t.Fatalf("launch script query missing socket prefix %q:\n%s", want, script)
	}
	if !strings.Contains(string(script), ShellQuote("show-options")) || !strings.Contains(string(script), ShellQuote("default-command")) {
		t.Fatalf("launch script did not query default-command:\n%s", script)
	}
	if strings.Contains(string(script), "2>/dev/null") {
		t.Fatalf("launch script suppresses the default-command query diagnostic:\n%s", script)
	}
}

func TestLaunchScriptReportsDefaultCommandQueryFailure(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	dir := t.TempDir()
	fakeTmux := filepath.Join(dir, "tmux")
	testenv.Must(t, os.WriteFile(fakeTmux, []byte("#!/bin/sh\necho 'permission denied' >&2\nexit 7\n"), 0o700))
	scriptPath := filepath.Join(dir, "launch.sh")
	script := launchScript("rm", []string{fakeTmux, "show-options", "-A", "-v", "-t", "am_fail", "default-command"}, nil, "", "", true)
	testenv.Must(t, os.WriteFile(scriptPath, []byte(script), 0o700))
	setClientEnvironment(t, map[string]string{})

	out, err := exec.Command("/bin/sh", scriptPath).CombinedOutput()
	exitErr, ok := err.(*exec.ExitError)
	if !ok || exitErr.ExitCode() != 7 {
		t.Fatalf("launch script error = %v, want exit status 7:\n%s", err, out)
	}
	if !strings.Contains(string(out), "permission denied") || !strings.Contains(string(out), "default-command query failed") {
		t.Fatalf("launch script output = %q, want query diagnostic and failure", out)
	}
}

func TestLaunchScriptWithoutBashSetsDefaultCommandArgv0(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	shPath, err := exec.LookPath("sh")
	testenv.Must(t, err)
	shAbs, err := filepath.Abs(shPath)
	testenv.Must(t, err)
	rmPath, err := exec.LookPath("rm")
	testenv.Must(t, err)
	rmAbs, err := filepath.Abs(rmPath)
	testenv.Must(t, err)

	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	testenv.Must(t, os.Mkdir(bin, 0o700))
	testenv.Must(t, os.Symlink(shAbs, filepath.Join(bin, "sh")))
	testenv.Must(t, os.Symlink(rmAbs, filepath.Join(bin, "rm")))
	t.Setenv("PATH", bin)

	report := filepath.Join(dir, "argv0")
	defaultCommand := "printf '%s\\n' \"$0\" > " + ShellQuote(report) + "; exec /bin/sh"
	fakeTmux := filepath.Join(dir, "tmux")
	testenv.Must(t, os.WriteFile(fakeTmux, []byte("#!/bin/sh\nprintf '%s\\n' "+ShellQuote(defaultCommand)+"\n"), 0o700))
	scriptPath := filepath.Join(dir, "launch.sh")
	script := launchScript("rm", []string{fakeTmux, "show-options", "-A", "-v", "-t", "am_nobash", "default-command"}, nil, "", "", true)
	testenv.Must(t, os.WriteFile(scriptPath, []byte(script), 0o700))
	setClientEnvironment(t, map[string]string{})
	unsetProcessEnv(t, "BASH_ENV")

	cmd := exec.Command("/bin/sh", scriptPath)
	cmd.Env = environmentWith(map[string]string{"PATH": bin, "SHELL": shAbs})
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("launch script: %v: %s", err, out)
	}
	if got, want := strings.TrimSpace(readFileIfPresent(t, report)), filepath.Base(shAbs); got != want {
		t.Fatalf("default-command $0 = %q, want %q", got, want)
	}
}
