//go:build !windows

package app

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/lifecyclehook"
	"github.com/YoanWai/agent-manager/internal/store"
	"github.com/YoanWai/agent-manager/internal/tmux"
	"github.com/google/uuid"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestStopHooksKillsARunningHookAndKeepsTheStoreOpen(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	driver, err := tmux.NewWithSocket("amhooktest-" + uuid.NewString()[:8])
	if err != nil {
		t.Fatalf("tmux driver: %v", err)
	}
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	command := []string{"sh", "-c", "echo $$ > " + pidFile + "; exec sleep 30"}
	hooks := "schema_version = 1\n\n[[hooks.session_start]]\ncommand = [\"sh\", \"-c\", \"echo $$ > " + pidFile + "; exec sleep 30\"]\ntimeout = \"30s\"\n"
	testenv.Must(t, os.WriteFile(filepath.Join(dir, lifecyclehook.HooksFile), []byte(hooks), 0o600))
	local, err := OpenLocal(dir, "test", driver)
	if err != nil {
		t.Fatalf("OpenLocal: %v", err)
	}
	defer local.Close()
	if _, err := local.Runtime.Store.ClaimHookShown(lifecyclehook.Fingerprint(lifecyclehook.EventSessionStart, command)); err != nil {
		t.Fatal(err)
	}
	local.Runtime.Events.Emit(lifecyclehook.Event{Name: lifecyclehook.EventSessionStart, Session: store.Session{ID: "s1", Tool: "claude"}})
	var pid int
	if !testenv.WaitFor(10*time.Second, func() bool {
		if raw, err := os.ReadFile(pidFile); err == nil {
			pid, _ = strconv.Atoi(strings.TrimSpace(string(raw)))
		}
		return pid != 0
	}) {
		t.Fatal("the hook never started")
	}
	started := time.Now()
	local.StopHooks()
	if took := time.Since(started); took > 5*time.Second {
		t.Fatalf("StopHooks waited %s for a 30s hook", took)
	}
	if err := syscall.Kill(pid, 0); err == nil {
		t.Fatalf("hook %d still runs after StopHooks", pid)
	}
	if _, err := local.Runtime.Store.Setting("notifications"); err != nil {
		t.Fatalf("StopHooks closed the store: %v", err)
	}
}

type releasingWriter struct {
	mu      sync.Mutex
	text    bytes.Buffer
	release string
}

func (w *releasingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := os.WriteFile(w.release, nil, 0o600); err != nil {
		return 0, err
	}
	return w.text.Write(p)
}

func (w *releasingWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.text.String()
}

func TestCloseSaysItWaitsForARunningHook(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	driver, err := tmux.NewWithSocket("amhooktest-" + uuid.NewString()[:8])
	if err != nil {
		t.Fatalf("tmux driver: %v", err)
	}
	dir := t.TempDir()
	release := filepath.Join(dir, "release")
	command := []string{"sh", "-c", "while [ ! -f " + release + " ]; do sleep 0.02; done"}
	hooks := "schema_version = 1\n\n[[hooks.session_start]]\ncommand = [\"sh\", \"-c\", " + strconv.Quote(command[2]) + "]\ntimeout = \"30s\"\n"
	testenv.Must(t, os.WriteFile(filepath.Join(dir, lifecyclehook.HooksFile), []byte(hooks), 0o600))
	out := &releasingWriter{release: release}
	defer func(after time.Duration, previous io.Writer) { drainNoticeAfter, drainNoticeOut = after, previous }(drainNoticeAfter, drainNoticeOut)
	drainNoticeAfter, drainNoticeOut = 10*time.Millisecond, out
	local, err := OpenLocal(dir, "test", driver)
	if err != nil {
		t.Fatalf("OpenLocal: %v", err)
	}
	if _, err := local.Runtime.Store.ClaimHookShown(lifecyclehook.Fingerprint(lifecyclehook.EventSessionStart, command)); err != nil {
		t.Fatal(err)
	}
	local.Runtime.Events.Emit(lifecyclehook.Event{Name: lifecyclehook.EventSessionStart, Session: store.Session{ID: "s1", Tool: "claude"}})
	testenv.Must(t, local.Close())
	if got, want := out.String(), "Waiting up to 30s for running hooks to finish.\n"; got != want {
		t.Fatalf("notice = %q, want %q", got, want)
	}
	if failures, err := os.ReadFile(filepath.Join(dir, lifecyclehook.LogFile)); err == nil {
		t.Fatalf("the hook was stopped instead of drained: %s", failures)
	}
}

func TestOpenLocalLeavesExistingSessionEnvironmentAlone(t *testing.T) {
	if _, err := exec.LookPath(tmux.Binary); err != nil {
		t.Skip(tmux.Binary + " not installed")
	}
	// Keep the socket directory short: macOS fails to bind tmux's socket when
	// t.TempDir() plus the test name pushes the Unix socket path past its limit.
	dir, err := os.MkdirTemp("/tmp", "amappenv-")
	testenv.Must(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	home := filepath.Join(dir, "home")
	testenv.Must(t, os.Mkdir(home, 0o700))
	t.Setenv("TMUX_TMPDIR", dir)
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	socket := "amappenv" + strings.ReplaceAll(uuid.NewString(), "-", "")[:8]
	baseEnv := func(extra map[string]string) []string {
		skip := map[string]bool{
			"HOME": true, "TMUX": true, "TMUX_PANE": true, "TMUX_TMPDIR": true,
			"DISPLAY": true, "XAUTHORITY": true, "WAYLAND_DISPLAY": true,
			"XDG_RUNTIME_DIR": true, "DBUS_SESSION_BUS_ADDRESS": true,
			"SSH_CONNECTION": true, "SSH_CLIENT": true, "SSH_TTY": true,
		}
		var env []string
		for _, entry := range os.Environ() {
			name, _, _ := strings.Cut(entry, "=")
			if !skip[name] {
				env = append(env, entry)
			}
		}
		env = append(env, "HOME="+home, "TMUX_TMPDIR="+dir)
		for name, value := range extra {
			env = append(env, name+"="+value)
		}
		return env
	}
	runTmux := func(extra map[string]string, args ...string) string {
		t.Helper()
		cmd := exec.Command(tmux.Binary, tmux.SocketArgs(socket, args...)...)
		cmd.Env = baseEnv(extra)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %v: %v: %s", args, err, strings.TrimSpace(string(out)))
		}
		return string(out)
	}
	runTmux(map[string]string{"DISPLAY": ":0"}, "new-session", "-d", "-s", "am_desktop", "sleep 60")
	t.Cleanup(func() {
		cmd := exec.Command(tmux.Binary, tmux.SocketArgs(socket, "kill-server")...)
		cmd.Env = baseEnv(nil)
		_ = cmd.Run()
	})
	show := func(args ...string) string {
		out := runTmux(nil, append([]string{"show-environment"}, args...)...)
		lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
		sort.Strings(lines)
		return strings.Join(lines, "\n")
	}
	globalBefore := show("-g")
	desktopBefore := show("-t", "am_desktop")

	// The TUI and serve --background both open the local app through
	// OpenLocal in a process that may still carry SSH connection variables.
	t.Setenv("DISPLAY", "localhost:10.0")
	t.Setenv("SSH_CONNECTION", "203.0.113.7 51022 198.51.100.2 22")
	t.Setenv("SSH_CLIENT", "203.0.113.7 51022 22")
	t.Setenv("SSH_TTY", "/dev/pts/11")
	driver, err := tmux.NewWithSocket(socket)
	if err != nil {
		t.Fatalf("tmux driver: %v", err)
	}
	local, err := OpenLocal(filepath.Join(dir, "profile"), "test", driver)
	if err != nil {
		t.Fatalf("OpenLocal: %v", err)
	}
	defer local.Close()

	if got := show("-t", "am_desktop"); got != desktopBefore {
		t.Errorf("existing session changed:\nbefore:\n%s\nafter:\n%s", desktopBefore, got)
	}
	if got := show("-g"); got != globalBefore {
		t.Errorf("global environment changed:\nbefore:\n%s\nafter:\n%s", globalBefore, got)
	}
}

func TestOpenLocalRunsTheUpgradedHookOnceAfterTheVersionChanges(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	driver, err := tmux.NewWithSocket("amupgradetest-" + uuid.NewString()[:8])
	if err != nil {
		t.Fatalf("tmux driver: %v", err)
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	command := []string{"sh", "-c", `echo "$AM_EVENT $AM_VERSION_PREVIOUS $AM_VERSION_CURRENT" >> ` + tmux.ShellQuote(out)}
	hooks := "schema_version = 1\n\n[[hooks.upgraded]]\ncommand = [\"sh\", \"-c\", " + strconv.Quote(command[2]) + "]\n"
	testenv.Must(t, os.WriteFile(filepath.Join(dir, lifecyclehook.HooksFile), []byte(hooks), 0o600))
	for _, version := range []string{"v0.52.0", "v0.53.0", "v0.53.0"} {
		local, err := OpenLocal(dir, version, driver)
		if err != nil {
			t.Fatalf("OpenLocal: %v", err)
		}
		if _, err := local.Runtime.Store.ClaimHookShown(lifecyclehook.Fingerprint(lifecyclehook.EventUpgraded, command)); err != nil {
			t.Fatal(err)
		}
		testenv.Must(t, local.Close())
	}
	// The first open claims the banner for the hook, and Close waits for
	// the hook, so the log is complete here.
	if raw, _ := os.ReadFile(out); string(raw) != "upgraded v0.52.0 v0.53.0\n" {
		t.Fatalf("hook log = %q", raw)
	}
}
