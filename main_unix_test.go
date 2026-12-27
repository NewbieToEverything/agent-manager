//go:build !windows

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/hooks"
	"github.com/YoanWai/agent-manager/internal/stderrlog"
	"github.com/YoanWai/agent-manager/internal/tmux"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

// Piped output is not a terminal, and Setsid drops the controlling
// terminal that a TUI would open. A no-argument start prints usage and
// exits 0 instead of failing that open, whether or not tmux is installed.
func TestMainHeadlessNoArgsPrintsUsage(t *testing.T) {
	if prepareMainProcess() {
		main()
		return
	}
	root, err := os.MkdirTemp("/tmp", "ammain")
	testenv.Must(t, err)
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Errorf("remove startup test directory: %v", err)
		}
	})
	for _, dir := range []string{"home", "config", "tmux"} {
		testenv.Must(t, os.Mkdir(filepath.Join(root, dir), 0o755))
	}

	cmd := mainTestCommand(t)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Env = replaceEnv(cmd.Env,
		"HOME", filepath.Join(root, "home"),
		"XDG_CONFIG_HOME", filepath.Join(root, "config"),
		"TMUX_TMPDIR", filepath.Join(root, "tmux"),
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("agent-manager with no terminal: %v\nstdout:\n%s\nstderr:\n%s", err, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "Usage: agent-manager [command]") {
		t.Fatalf("agent-manager did not print usage:\n%s", stdout.String())
	}
	if strings.Contains(stdout.String(), noTerminalNotice) {
		t.Fatalf("stdout included the terminal notice:\n%s", stdout.String())
	}
	if stderr.String() != noTerminalNotice+"\n" {
		t.Fatalf("stderr = %q, want the terminal notice", stderr.String())
	}
}

// A process a managed pane started speaks for that pane's session, whatever
// session its variable names.
func TestCallerSessionTrustsThePaneThatStartedTheProcess(t *testing.T) {
	if reportCaller(t) {
		return
	}
	id := "ca11ab1e"
	got := callerFromPane(t, id, func(command string) string { return command })
	if got != id {
		t.Fatalf("callerSession in the pane with another session's variable = %q, want %q", got, id)
	}
}

func TestCallerSessionStopsAtTheDaemonACLIStarted(t *testing.T) {
	if reportCaller(t) {
		return
	}
	got := callerFromPane(t, "ca11ab1e", func(command string) string {
		dir := t.TempDir()
		testenv.Must(t, os.Symlink("/bin/sh", filepath.Join(dir, "claude")))
		testenv.Must(t, os.WriteFile(filepath.Join(dir, "daemon"), []byte(command+"\ntrue\n"), 0o600))
		return "cd " + tmux.ShellQuote(dir) + " && ./claude daemon run"
	})
	if got != "" {
		t.Fatalf("callerSession below a CLI's daemon = %q, want none", got)
	}
}

func reportCaller(t *testing.T) bool {
	t.Helper()
	out := os.Getenv("AGENT_MANAGER_CALLER_OUT")
	if out == "" {
		return false
	}
	testenv.Must(t, os.WriteFile(out+".part", []byte(callerSession(t.TempDir())), 0o644))
	testenv.Must(t, os.Rename(out+".part", out))
	return true
}

func callerFromPane(t *testing.T, id string, launch func(command string) string) string {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	isolateTmux(t)
	driver, err := tmux.New()
	if err != nil {
		t.Fatalf("tmux driver: %v", err)
	}
	out := filepath.Join(t.TempDir(), "caller")
	command := "AGENT_MANAGER_CALLER_OUT=" + tmux.ShellQuote(out) + " " + hooks.EnvSessionID + "=deadbeef " +
		tmux.ShellQuote(os.Args[0]) + " -test.run='^" + t.Name() + "$'"
	if err := driver.Create(id, os.TempDir(), launch(command)+"; sleep 60", nil, 80, 24); err != nil {
		t.Fatalf("create the pane: %v", err)
	}
	t.Cleanup(func() { driver.Kill(id) })

	var got []byte
	testenv.WaitFor(10*time.Second, func() bool {
		got, err = os.ReadFile(out)
		return err == nil
	})
	if err != nil {
		t.Fatalf("the process in the pane reported no caller: %v", err)
	}
	return string(got)
}

// The child inherits descriptor 2 the way a fork does before it execs, which
// no exec.Cmd field changes.
func TestStderrStaysOffTheScreenWhileTheUIRuns(t *testing.T) {
	if done := os.Getenv("AGENT_MANAGER_STDERR_DONE"); done != "" {
		os.Args = []string{"agent-manager"}
		go func() {
			time.Sleep(2 * time.Second)
			child := exec.Command("sh", "-c", "echo stray-child-line >&2")
			child.Stderr = os.Stderr
			if err := child.Run(); err != nil {
				panic(err)
			}
			if err := os.WriteFile(done, nil, 0o600); err != nil {
				panic(err)
			}
			testenv.WaitFor(time.Minute, func() bool { _, err := os.Stat(done); return err != nil })
			_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
		}()
		main()
		_, _ = syscall.Write(2, []byte("stderr-is-back\n"))
		return
	}
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	isolateTmux(t)
	env, configDir := nonInteractiveConfigDir(t.TempDir())
	done := filepath.Join(t.TempDir(), "done")
	socket := filepath.Join(os.Getenv("TMUX_TMPDIR"), "screen")
	run := func(args ...string) string {
		t.Helper()
		command := exec.Command("tmux", append([]string{"-S", socket, "-f", os.DevNull}, args...)...)
		command.Env = replaceEnv(os.Environ(), append(env, "AGENT_MANAGER_STDERR_DONE", done, "HTTPS_PROXY", "http://127.0.0.1:1")...)
		out, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %v: %v: %s", args, err, out)
		}
		return string(out)
	}
	run("new-session", "-d", "-x", "110", "-y", "30",
		tmux.ShellQuote(os.Args[0])+" -test.run='^"+t.Name()+"$'; sleep 60")
	t.Cleanup(func() { run("kill-server") })

	if !testenv.WaitFor(20*time.Second, func() bool { _, err := os.Stat(done); return err == nil }) {
		t.Fatalf("the child never wrote:\n%s", run("capture-pane", "-p"))
	}
	time.Sleep(200 * time.Millisecond)
	if alternate := strings.TrimSpace(run("display-message", "-p", "#{alternate_on}")); alternate != "1" {
		t.Fatalf("the UI was not up when the child wrote:\n%s", run("capture-pane", "-p"))
	}
	if screen := run("capture-pane", "-p"); strings.Contains(screen, "stray-child-line") {
		t.Errorf("stderr painted over the UI:\n%s", screen)
	}
	logged, err := os.ReadFile(filepath.Join(configDir, stderrlog.FileName))
	if err != nil || string(logged) != "stray-child-line\n" {
		t.Errorf("stderr.log = %q, %v", logged, err)
	}

	testenv.Must(t, os.Remove(done))
	if !testenv.WaitFor(20*time.Second, func() bool { return strings.Contains(run("capture-pane", "-p"), "stderr-is-back") }) {
		t.Errorf("stderr did not return to the terminal:\n%s", run("capture-pane", "-p"))
	}
}
