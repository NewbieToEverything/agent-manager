package hermes

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/hooks"
	"github.com/YoanWai/agent-manager/internal/mcpreg"
	"github.com/YoanWai/agent-manager/internal/testenv"
	"github.com/YoanWai/agent-manager/internal/tmux"
)

func TestApplyHermesSkipsWhenMarkerMatches(t *testing.T) {
	dir := t.TempDir()
	testenv.Must(t, os.WriteFile(filepath.Join(dir, "mcp-hermes-registered"), []byte("/opt/bin/agent-manager"), 0o644))
	command, err := mcpreg.Apply(addMCP, "/opt/bin/agent-manager", dir, "hermes --cli", map[string]string{})
	testenv.Must(t, err)
	if command != "hermes --cli" {
		t.Fatalf("command = %q", command)
	}
}

func TestValidHermesMCPEntry(t *testing.T) {
	enabled := true
	entry := mcpEntry{
		Command: "/opt/bin/agent-manager",
		Args:    []string{"mcp"},
		Env:     map[string]string{"AGENT_MANAGER_SESSION_ID": "${AGENT_MANAGER_SESSION_ID}"},
		Enabled: &enabled,
	}
	if !validEntry(entry, "/opt/bin/agent-manager") {
		t.Fatal("valid Hermes MCP entry was rejected")
	}
	entry.Args = []string{"wrong"}
	if validEntry(entry, "/opt/bin/agent-manager") {
		t.Fatal("Hermes MCP entry with wrong args was accepted")
	}
}

func TestApplyHermesRegistersAndVerifies(t *testing.T) {
	dir := testenv.FakeCLI(t, "hermes", `if [ "$1" = "config" ] && [ "$2" = "get" ]; then
  if [ -n "$AGENT_MANAGER_SESSION_ID" ]; then
    touch "$FAKE_HERMES_LEAK"
  fi
  if [ -f "$FAKE_HERMES_STATE" ]; then
    printf '{"command":"%s","args":["mcp"],"env":{"AGENT_MANAGER_SESSION_ID":"${AGENT_MANAGER_SESSION_ID}"},"enabled":true}\n' "$FAKE_HERMES_EXE"
    exit 0
  fi
  exit 1
fi
if [ "$1" = "mcp" ] && [ "$2" = "add" ]; then
  printf '%s\n' "$@" > "$FAKE_HERMES_ARGS"
  sed -n l > "$FAKE_HERMES_STDIN"
  touch "$FAKE_HERMES_STATE"
  exit 0
fi
exit 1
`)
	state := filepath.Join(dir, "registered")
	argsPath := filepath.Join(dir, "args")
	stdinPath := filepath.Join(dir, "stdin")
	leakPath := filepath.Join(dir, "leaked")
	exe := "/opt/bin/agent-manager"
	t.Setenv("FAKE_HERMES_STATE", state)
	t.Setenv("FAKE_HERMES_ARGS", argsPath)
	t.Setenv("FAKE_HERMES_STDIN", stdinPath)
	t.Setenv("FAKE_HERMES_LEAK", leakPath)
	t.Setenv("FAKE_HERMES_EXE", exe)
	t.Setenv(hooks.EnvSessionID, "parent-session")

	command, err := mcpreg.Apply(addMCP, exe, dir, "hermes --cli", map[string]string{})
	testenv.Must(t, err)
	if command != "hermes --cli" {
		t.Fatalf("command = %q", command)
	}
	args, err := os.ReadFile(argsPath)
	testenv.Must(t, err)
	wantArgs := "mcp\nadd\nagent-manager\n--command\n/opt/bin/agent-manager\n--env\nAGENT_MANAGER_SESSION_ID=${AGENT_MANAGER_SESSION_ID}\n--args\nmcp\n"
	if string(args) != wantArgs {
		t.Fatalf("hermes args = %q want %q", args, wantArgs)
	}
	stdin, err := os.ReadFile(stdinPath)
	testenv.Must(t, err)
	if string(stdin) != "$\n" {
		t.Fatalf("hermes stdin = %q want one blank answer", stdin)
	}
	if _, err := os.Stat(leakPath); !os.IsNotExist(err) {
		t.Fatal("config verification expanded the parent manager's session id")
	}
	marker, err := os.ReadFile(filepath.Join(dir, "mcp-hermes-registered"))
	if err != nil || string(marker) != exe {
		t.Fatalf("marker = %q err=%v", marker, err)
	}
}

func TestApplyHermesReportsMissingMCPSupport(t *testing.T) {
	// A Homebrew Hermes without the optional SDK: add refuses to connect,
	// saves nothing, and still exits 0 after its save-anyway prompt.
	dir := testenv.FakeCLI(t, "hermes", `if [ "$1" = "config" ]; then
  exit 1
fi
printf "Failed to connect: MCP server 'agent-manager' requires the 'mcp' Python SDK, but it is not installed. Run 'hermes setup' to install MCP support, then retry.\n"
exit 0
`)

	_, err := mcpreg.Apply(addMCP, "/opt/bin/agent-manager", dir, "hermes --cli", map[string]string{})
	var missing config.SetupError
	if !errors.As(err, &missing) || missing.Binary != "hermes" {
		t.Fatalf("err = %v, want a config.SetupError for hermes", err)
	}
}

func TestPythonFromVersionReadsInstallDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture is a POSIX install layout")
	}
	version := "Hermes Agent v0.20.0 (2026.8.3)\n" +
		"Install directory: /opt/homebrew/Cellar/hermes-agent/2026.8.3_1/libexec/lib/python3.14/site-packages\n" +
		"Python: 3.14.7\n" +
		"OpenAI SDK: 2.24.0\n"
	want := "/opt/homebrew/Cellar/hermes-agent/2026.8.3_1/libexec/bin/python3"
	if got := pythonFromVersion(version); got != want {
		t.Fatalf("pythonFromVersion = %q, want %q", got, want)
	}
	bare := "Hermes Agent v0.20.0 (2026.8.3)\nPython: 3.14.7\n"
	if got := pythonFromVersion(bare); got != "" {
		t.Fatalf("version output naming no install directory = %q, want no interpreter", got)
	}
	elsewhere := "Install directory: /opt/hermes/src\n"
	if got := pythonFromVersion(elsewhere); got != "" {
		t.Fatalf("install directory outside a python prefix = %q, want no interpreter", got)
	}
}

func fakeHermesEnvironment(t *testing.T, pipStatus int) string {
	t.Helper()
	root := t.TempDir()
	sitePackages := filepath.Join(root, "lib", "python3.14", "site-packages")
	testenv.Must(t, os.MkdirAll(sitePackages, 0o755))
	testenv.Must(t, os.MkdirAll(filepath.Join(root, "bin"), 0o755))
	python := fmt.Sprintf("#!/bin/sh\nexit %d\n", pipStatus)
	testenv.Must(t, os.WriteFile(filepath.Join(root, "bin", "python3"), []byte(python), 0o755))
	testenv.FakeCLI(t, "hermes", "printf 'Install directory: %s\\n' "+tmux.ShellQuote(sitePackages)+"\n")
	return filepath.Join(root, "bin", "python3")
}

func TestHermesPipCommandNamesTheInterpreterThatHasPip(t *testing.T) {
	python := fakeHermesEnvironment(t, 0)
	if got, err := pipCommand(context.Background()); err != nil || got != tmux.ShellInvoke(python)+" -m pip install mcp" {
		t.Fatalf("pipCommand = %q, %v, want an install command", got, err)
	}
}

func TestHermesPipCommandIsEmptyWithoutPip(t *testing.T) {
	fakeHermesEnvironment(t, 1)
	if got, err := pipCommand(context.Background()); err != nil || got != "" {
		t.Fatalf("pipCommand = %q, %v, want none when the interpreter has no pip", got, err)
	}
}

func TestRegisterWrapsExitError(t *testing.T) {
	dir := testenv.FakeCLI(t, "hermes", `if [ "$1" = "config" ]; then
  exit 1
fi
printf 'registration failed\n' >&2
exit 7
`)
	err := register(context.Background(), "/opt/bin/agent-manager", dir)
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("error should wrap exec.ExitError, got %v", err)
	}
	if exitErr.ExitCode() != 7 {
		t.Fatalf("exit code = %d, want 7", exitErr.ExitCode())
	}
}

// Hermes runs several commands; the limit covers all of them, so three
// commands that each finish well inside it still use the budget up together.
func TestApplySharesOneBudgetAcrossTheCommandsOfARegistration(t *testing.T) {
	dir := testenv.FakeCLI(t, "hermes", "sleep 0.3\nexit 0\n")
	clitest.ShortenRegistration(t, 500*time.Millisecond)

	_, err := mcpreg.Apply(addMCP, "/opt/bin/agent-manager", dir, "hermes", map[string]string{})
	var timeout *mcpreg.TimeoutError
	if !errors.As(err, &timeout) {
		t.Fatalf("err = %v, want the whole registration timed out", err)
	}
	if timeout.Tool != "hermes" {
		t.Fatalf("timeout names %q, want hermes", timeout.Tool)
	}
	clitest.NoMCPMarker(t, dir, "hermes")
}

func TestApplyPreservesHermesSDKCheckTimeout(t *testing.T) {
	for _, step := range []string{"version", "pip"} {
		t.Run(step, func(t *testing.T) {
			python := fakeHermesEnvironment(t, 0)
			version := "printf 'Install directory: %s\\n' " + tmux.ShellQuote(filepath.Join(filepath.Dir(filepath.Dir(python)), "lib", "python3.14", "site-packages"))
			if step == "version" {
				version = "exec sleep 30"
			} else {
				testenv.Must(t, os.WriteFile(python, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755))
			}
			dir := testenv.FakeCLI(t, "hermes", "case \"$1\" in\nconfig) exit 1 ;;\n--version) "+version+" ;;\n*) printf \"requires the 'mcp' Python SDK\\n\" ;;\nesac\n")
			clitest.ShortenRegistration(t, 300*time.Millisecond)
			_, err := mcpreg.Apply(addMCP, "/opt/bin/agent-manager", dir, "hermes", map[string]string{})
			var timeout *mcpreg.TimeoutError
			if !errors.As(err, &timeout) || timeout.Tool != "hermes" {
				t.Fatalf("err = %v, want a Hermes TimeoutError", err)
			}
			var missing config.SetupError
			if errors.As(err, &missing) {
				t.Fatalf("timeout became an unavailable-SDK error: %v", err)
			}
			clitest.NoMCPMarker(t, dir, "hermes")
		})
	}
}

func TestNeedsSDKNamesThePipCommandAndItsAbsence(t *testing.T) {
	if text := needsSDK("").Explained; !strings.Contains(text, "Install the mcp package into the Python that runs Hermes") {
		t.Fatalf("no pip command = %q", text)
	}
	if text := needsSDK("pip install mcp").Explained; !strings.Contains(text, "Run `pip install mcp`") {
		t.Fatalf("a pip command = %q", text)
	}
}
