// Package clitest is what the tests in the CLI folders share.
package clitest

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/mcpreg"
	"github.com/YoanWai/agent-manager/internal/sessionreport"
	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

// Main runs a folder's tests away from the developer's own agent config. In a
// process Models started it is the stand-in CLI named there, one of fakes.
func Main(m *testing.M, fakes map[string]func() error) {
	if name := os.Getenv(fakeVar); name != "" {
		if err := runFake(name, fakes); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		os.Exit(0)
	}
	cleanup, err := testenv.IsolateAgentHome()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	cleanup()
	os.Exit(code)
}

// Engine reads panes by one CLI's definition alone.
func Engine(t testing.TB, name string, load func() (config.CLI, error)) *status.Engine {
	t.Helper()
	cli, err := load()
	testenv.Must(t, err)
	cfg, err := config.New(map[string]config.CLI{name: cli})
	testenv.Must(t, err)
	engine, err := status.NewEngine(cfg)
	testenv.Must(t, err)
	return engine
}

// OddExe is an agent-manager path every generated command has to quote.
const OddExe = `/opt/a b/it's "here"/agent-manager`

// RowCLI is the name the row of a Target runs, which no folder has.
const RowCLI = "acme"

// Target is a launch to wire reporting into, over directories of its own.
func Target(t testing.TB) sessionreport.Target {
	t.Helper()
	hooksDir := t.TempDir()
	return sessionreport.Target{
		CLI: RowCLI, Exe: OddExe, HooksDir: hooksDir, Cwd: t.TempDir(),
		SettingsFile: filepath.Join(hooksDir, "row.settings.json"), StatusFile: filepath.Join(hooksDir, "row.status"), TelemetryFile: filepath.Join(hooksDir, "row.otel"),
		SessionID: "row", Launch: "1", Tracks: true,
	}
}

// ShortenRegistration gives every MCP registration of the test only limit.
func ShortenRegistration(t testing.TB, limit time.Duration) {
	t.Helper()
	saved := mcpreg.RegistrationTimeout
	mcpreg.RegistrationTimeout = limit
	t.Cleanup(func() { mcpreg.RegistrationTimeout = saved })
}
