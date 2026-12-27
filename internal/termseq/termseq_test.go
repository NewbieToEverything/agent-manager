package termseq

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func swap(tmux bool) (*strings.Builder, func()) {
	origOut, origTmux := Out, inTmux
	var sink strings.Builder
	Out, inTmux = &sink, func() bool { return tmux }
	return &sink, func() { Out, inTmux = origOut, origTmux }
}

// tmux forwards a passthrough payload after undoubling ESC bytes; a
// sequence wrapped without the doubling reaches the terminal truncated at
// its own first ESC.
func TestPassthroughDoublesEscapes(t *testing.T) {
	got := Passthrough("\x1b]11;#0f1115\x07")
	want := "\x1bPtmux;\x1b\x1b]11;#0f1115\x07\x1b\\"
	if got != want {
		t.Fatalf("wrapped = %q, want %q", got, want)
	}
}

func TestEmitWrapsOnlyUnderTmux(t *testing.T) {
	sink, restore := swap(false)
	defer restore()
	testenv.Must(t, Emit("\x1b]111\x07"))
	if got := sink.String(); got != "\x1b]111\x07" {
		t.Fatalf("bare emit = %q", got)
	}

	sink, restoreTmux := swap(true)
	defer restoreTmux()
	testenv.Must(t, Emit("\x1b]111\x07"))
	if got := sink.String(); got != "\x1bPtmux;\x1b\x1b]111\x07\x1b\\" {
		t.Fatalf("tmux emit = %q", got)
	}
}

func TestEnablePassthroughOnlyRunsUnderTmux(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	binDir := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "args")
	t.Setenv("TERMSEQ_TMUX_ARGS", argsFile)
	t.Setenv("PATH", binDir)
	// The failing fake records any invocation, making both sides of the guard observable.
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$TERMSEQ_TMUX_ARGS\"\nexit 1\n"
	if err := os.WriteFile(filepath.Join(binDir, "tmux"), []byte(script), 0o700); err != nil {
		t.Fatalf("write fake tmux: %v", err)
	}

	t.Setenv("TMUX", "")
	EnablePassthrough()
	if _, err := os.Stat(argsFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("tmux ran outside tmux: %v", err)
	}

	t.Setenv("TMUX", "/tmp/fake,1,0")
	EnablePassthrough()
	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read tmux arguments: %v", err)
	}
	if got, want := string(args), "set-option\n-p\nallow-passthrough\non\n"; got != want {
		t.Fatalf("tmux arguments = %q, want %q", got, want)
	}
}

// fakeSession stands in for the two places an SSH connection is recorded:
// this process's environment and the hosting tmux's session environment.
func fakeSession(t *testing.T, tmux bool, processValue, tmuxAnswer string, tmuxErr error) {
	t.Helper()
	origTmux, origGetenv, origShow := inTmux, getenv, tmuxSSHConnection
	t.Cleanup(func() { inTmux, getenv, tmuxSSHConnection = origTmux, origGetenv, origShow })
	inTmux = func() bool { return tmux }
	getenv = func(name string) string {
		if name == "SSH_CONNECTION" {
			return processValue
		}
		return ""
	}
	tmuxSSHConnection = func() (string, error) { return tmuxAnswer, tmuxErr }
}

func TestRemote(t *testing.T) {
	const connection = "203.0.113.7 51022 198.51.100.2 22"
	cases := []struct {
		name       string
		tmux       bool
		process    string
		tmuxAnswer string
		tmuxErr    error
		want       bool
	}{
		{name: "shell over ssh", process: connection, want: true},
		{name: "local shell", want: false},
		{name: "tmux last attached over ssh", tmux: true, tmuxAnswer: "SSH_CONNECTION=" + connection + "\n", want: true},
		{name: "tmux started over ssh, attached locally since", tmux: true, process: connection, tmuxAnswer: "-SSH_CONNECTION\n", want: false},
		{name: "tmux that does not track the variable", tmux: true, process: connection, tmuxErr: errors.New("unknown variable: SSH_CONNECTION"), want: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fakeSession(t, c.tmux, c.process, c.tmuxAnswer, c.tmuxErr)
			if got := Remote(); got != c.want {
				t.Fatalf("Remote() = %v, want %v", got, c.want)
			}
		})
	}
}

// Real tmux: Remote follows the session environment after a local client
// marks SSH_CONNECTION removed on the target session, and stays true after a
// real SSH client syncs its connection values.
func TestRemoteWithRealTmuxSessionEnvironment(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	tmuxBin, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux not installed")
	}
	dir, err := os.MkdirTemp("/tmp", "amterm-")
	testenv.Must(t, err)
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "sock")
	home := filepath.Join(dir, "home")
	testenv.Must(t, os.Mkdir(home, 0o700))
	runtimeDir := filepath.Join(dir, "runtime")
	testenv.Must(t, os.Mkdir(runtimeDir, 0o700))
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)

	baseEnv := func(extra map[string]string) []string {
		filtered := map[string]bool{
			"TMUX": true, "TMUX_PANE": true, "SSH_CONNECTION": true, "SSH_CLIENT": true,
			"SSH_TTY": true, "DISPLAY": true, "XAUTHORITY": true, "WAYLAND_DISPLAY": true,
			"XDG_RUNTIME_DIR": true, "DBUS_SESSION_BUS_ADDRESS": true,
		}
		var env []string
		for _, entry := range os.Environ() {
			name, _, _ := strings.Cut(entry, "=")
			if !filtered[name] {
				env = append(env, entry)
			}
		}
		env = append(env, "HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(dir, "config"), "XDG_RUNTIME_DIR="+runtimeDir)
		for name, value := range extra {
			env = append(env, name+"="+value)
		}
		return env
	}
	runTmux := func(extra map[string]string, args ...string) (string, error) {
		cmd := exec.Command(tmuxBin, append([]string{"-S", socket, "-f", os.DevNull}, args...)...)
		cmd.Env = baseEnv(extra)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	const remoteConnection = "203.0.113.7 51022 198.51.100.2 22"
	out, err := runTmux(map[string]string{
		"SSH_CONNECTION": remoteConnection,
		"SSH_CLIENT":     "203.0.113.7 51022 22",
		"SSH_TTY":        "/dev/pts/9",
	}, "new-session", "-d", "-s", "anchor", "sleep 60")
	if err != nil {
		t.Fatalf("start tmux server: %v: %s", err, out)
	}
	t.Cleanup(func() { _, _ = runTmux(nil, "kill-server") })

	paneOut, err := runTmux(nil, "list-panes", "-t", "anchor", "-F", "#{pane_id}")
	testenv.Must(t, err)
	pane := strings.TrimSpace(paneOut)
	if pane == "" {
		t.Fatal("anchor pane has no pane id")
	}
	t.Setenv("TMUX", socket+",1,0")
	t.Setenv("TMUX_PANE", pane)
	t.Setenv("SSH_CONNECTION", "")
	if !Remote() {
		t.Fatal("Remote() = false with SSH_CONNECTION in the tmux session, want true")
	}

	if out, err := runTmux(nil, "set-environment", "-t", "anchor", "-r", "SSH_CONNECTION"); err != nil {
		t.Fatalf("mark SSH_CONNECTION removed: %v: %s", err, out)
	}
	// The pane process may keep the value it started with; the tmux marker
	// must still win.
	t.Setenv("SSH_CONNECTION", "old-pane-process-value")
	if Remote() {
		t.Fatal("Remote() = true after SSH_CONNECTION was marked removed, want false")
	}

	const newConnection = "192.0.2.10 40000 198.51.100.20 22"
	if out, err := runTmux(nil, "set-environment", "-t", "anchor", "SSH_CONNECTION", newConnection); err != nil {
		t.Fatalf("set real SSH_CONNECTION: %v: %s", err, out)
	}
	if !Remote() {
		t.Fatal("Remote() = false with a real SSH_CONNECTION in the tmux session, want true")
	}
}
