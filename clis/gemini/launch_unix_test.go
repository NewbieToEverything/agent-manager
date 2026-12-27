//go:build !windows

package gemini

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/testenv"
	"github.com/YoanWai/agent-manager/internal/tmux"
)

func TestGeminiLogsTelemetryToAFileOfTheManagers(t *testing.T) {
	isolateGemini(t)
	target := clitest.Target(t)
	testenv.WriteFile(t, target.TelemetryFile, "from an earlier launch", time.Now())
	env := map[string]string{}
	command, err := clitest.Load(t, CLI).Report(target, "gemini --resume abc", env)
	follower := tmux.ShellQuote(clitest.OddExe) + " follow-telemetry --tool acme --file " + tmux.ShellQuote(target.TelemetryFile) + " </dev/null >/dev/null 2>&1 & "
	if err != nil || command != follower+"gemini --resume abc" {
		t.Fatalf("Report = %q, %v; want the follower started beside the agent", command, err)
	}
	want := map[string]string{
		"GEMINI_TELEMETRY_ENABLED":        "true",
		"GEMINI_TELEMETRY_TARGET":         "local",
		"GEMINI_TELEMETRY_OUTFILE":        target.TelemetryFile,
		"GEMINI_TELEMETRY_LOG_PROMPTS":    "false",
		"GEMINI_TELEMETRY_TRACES_ENABLED": "false",
	}
	for key, value := range want {
		if env[key] != value {
			t.Fatalf("env = %v, want %s=%s", env, key, value)
		}
	}
	if _, err := os.Stat(target.TelemetryFile); !os.IsNotExist(err) {
		t.Fatalf("an earlier launch's telemetry is still there: %v", err)
	}
}

// Gemini's environment overrides its settings, so a user with telemetry of
// their own keeps it and is told this session reports nothing.
func TestGeminiKeepsTheUsersOwnTelemetry(t *testing.T) {
	enabled := "{\n  // mine\n  \"telemetry\": {\"enabled\": true, \"target\": \"gcp\"} /* on */\n}"
	for _, tc := range []struct {
		name   string
		setup  func(t *testing.T, home, system, cwd string)
		wired  bool
		reason string
	}{
		{"no settings", func(*testing.T, string, string, string) {}, true, ""},
		{"telemetry off", func(t *testing.T, home, _, _ string) {
			testenv.WriteFile(t, filepath.Join(home, ".gemini", "settings.json"), `{"telemetry": {"enabled": false}, "url": "http://x//y"}`, time.Now())
		}, true, ""},
		{"user settings", func(t *testing.T, home, _, _ string) {
			testenv.WriteFile(t, filepath.Join(home, ".gemini", "settings.json"), enabled, time.Now())
		}, false, "its own telemetry settings are in use"},
		{"workspace settings", func(t *testing.T, _, _, cwd string) {
			testenv.WriteFile(t, filepath.Join(cwd, ".gemini", "settings.json"), enabled, time.Now())
		}, false, "its own telemetry settings are in use"},
		{"system settings", func(t *testing.T, _, system, _ string) {
			testenv.WriteFile(t, system, enabled, time.Now())
		}, false, "its own telemetry settings are in use"},
		{"system defaults", func(t *testing.T, _, system, _ string) {
			testenv.WriteFile(t, filepath.Join(filepath.Dir(system), "system-defaults.json"), enabled, time.Now())
		}, false, "its own telemetry settings are in use"},
		{"environment", func(t *testing.T, _, _, _ string) {
			t.Setenv("GEMINI_TELEMETRY_TARGET", "gcp")
		}, false, "its own telemetry settings are in use"},
		{"workspace .env", func(t *testing.T, _, _, cwd string) {
			testenv.WriteFile(t, filepath.Join(cwd, ".env"), "OTHER=1\nexport GEMINI_TELEMETRY_ENABLED=true\n", time.Now())
		}, false, "its own telemetry settings are in use"},
		{"home .gemini/.env", func(t *testing.T, home, _, _ string) {
			testenv.WriteFile(t, filepath.Join(home, ".gemini", ".env"), "GEMINI_TELEMETRY_TARGET=gcp\n", time.Now())
		}, false, "its own telemetry settings are in use"},
		{".env without telemetry", func(t *testing.T, _, _, cwd string) {
			testenv.WriteFile(t, filepath.Join(cwd, ".env"), "GEMINI_API_KEY=x\n", time.Now())
		}, true, ""},
		{"unreadable settings", func(t *testing.T, home, _, _ string) {
			testenv.WriteFile(t, filepath.Join(home, ".gemini", "settings.json"), `{"telemetry": `, time.Now())
		}, false, "settings.json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, system := isolateGemini(t)
			target := clitest.Target(t)
			tc.setup(t, home, system, target.Cwd)
			env := map[string]string{}
			command, err := clitest.Load(t, CLI).Report(target, "gemini", env)
			testenv.Must(t, err)
			if wired := env["GEMINI_TELEMETRY_OUTFILE"] != ""; wired != tc.wired {
				t.Fatalf("wired = %v, want %v (env %v)", wired, tc.wired, env)
			}
			if tc.wired {
				return
			}
			if len(env) != 0 || !strings.HasSuffix(command, "; gemini") || !strings.Contains(command, tc.reason) {
				t.Fatalf("command = %q env %v, want a notice naming %q", command, env, tc.reason)
			}
		})
	}
}

// isolateGemini points every settings file gemini reads at fresh paths and
// clears the user's own telemetry variables.
func isolateGemini(t *testing.T) (home, system string) {
	t.Helper()
	home = t.TempDir()
	system = filepath.Join(t.TempDir(), "settings.json")
	t.Setenv("HOME", home)
	t.Setenv("GEMINI_CLI_HOME", home)
	t.Setenv("GEMINI_CLI_SYSTEM_SETTINGS_PATH", system)
	t.Setenv("GEMINI_CLI_SYSTEM_DEFAULTS_PATH", "")
	for _, variable := range os.Environ() {
		if name, _, _ := strings.Cut(variable, "="); strings.HasPrefix(name, "GEMINI_TELEMETRY_") {
			t.Setenv(name, "")
			os.Unsetenv(name)
		}
	}
	return home, system
}
