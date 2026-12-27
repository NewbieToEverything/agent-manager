package gemini

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/YoanWai/agent-manager/internal/jsonc"
	"github.com/YoanWai/agent-manager/internal/sessionreport"
	"github.com/YoanWai/agent-manager/internal/tmux"
)

// logTelemetry has gemini log its telemetry to a file of the manager's own,
// where every log record names the conversation it belongs to, and nothing
// leaves the machine. The environment overrides the user's telemetry
// settings, so a user who turned telemetry on keeps theirs and the session
// reports nothing. Each launch starts the file afresh, so an agent from an
// earlier launch still running writes nowhere the poller reads. gemini
// writes metrics to it every few seconds, so a follower started beside the
// agent keeps it emptied while no manager runs.
func logTelemetry(target sessionreport.Target, command string, env map[string]string) (string, error) {
	inUse, err := telemetryInUse(target.Cwd)
	if err != nil {
		return sessionreport.Unwired(target, command, err.Error()), nil
	}
	if inUse {
		return sessionreport.Unwired(target, command, "its own telemetry settings are in use"), nil
	}
	if err := os.Remove(target.TelemetryFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	env["GEMINI_TELEMETRY_ENABLED"] = "true"
	env["GEMINI_TELEMETRY_TARGET"] = "local"
	env["GEMINI_TELEMETRY_OUTFILE"] = target.TelemetryFile
	env["GEMINI_TELEMETRY_LOG_PROMPTS"] = "false"
	env["GEMINI_TELEMETRY_TRACES_ENABLED"] = "false"
	follower := tmux.ShellQuote(target.Exe) + " follow-telemetry --tool " + target.CLI + " --file " + tmux.ShellQuote(target.TelemetryFile)
	return follower + " </dev/null >/dev/null 2>&1 & " + command, nil
}

// telemetryInUse reads, without writing, whether the user already has
// gemini's telemetry on: through a GEMINI_TELEMETRY_ variable in the
// environment or in the .env file gemini loads, or through
// telemetry.enabled in any settings file gemini loads for cwd. The paths
// follow gemini-cli's own loader.
func telemetryInUse(cwd string) (bool, error) {
	for _, variable := range os.Environ() {
		if strings.HasPrefix(variable, "GEMINI_TELEMETRY_") {
			return true, nil
		}
	}
	if inUse, err := envFileSetsTelemetry(cwd); err != nil || inUse {
		return inUse, err
	}
	paths, err := settingsPaths(cwd)
	if err != nil {
		return false, err
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return false, err
		}
		var settings struct {
			Telemetry struct {
				Enabled bool `json:"enabled"`
			} `json:"telemetry"`
		}
		plain, _ := jsonc.StripComments(data)
		if err := json.Unmarshal(plain, &settings); err != nil {
			return false, fmt.Errorf("%s: %w", path, err)
		}
		if settings.Telemetry.Enabled {
			return true, nil
		}
	}
	return false, nil
}

// envFileSetsTelemetry reads the .env file gemini would load for cwd:
// the nearest .gemini/.env or .env walking up from cwd, then the home
// directory's. gemini loads .gemini/.env only for a trusted folder, which
// is not known here, so both files at the level gemini stops at count.
func envFileSetsTelemetry(cwd string) (bool, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return false, err
	}
	for dir := filepath.Clean(cwd); ; dir = filepath.Dir(dir) {
		found, inUse, err := envFilesSetTelemetry(filepath.Join(dir, ".gemini", ".env"), filepath.Join(dir, ".env"))
		if err != nil || found {
			return inUse, err
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	_, inUse, err := envFilesSetTelemetry(filepath.Join(home, ".gemini", ".env"), filepath.Join(home, ".env"))
	return inUse, err
}

func envFilesSetTelemetry(paths ...string) (found, inUse bool, err error) {
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return true, false, err
		}
		found = true
		for line := range strings.SplitSeq(string(data), "\n") {
			line = strings.TrimPrefix(strings.TrimSpace(line), "export ")
			if strings.HasPrefix(strings.TrimSpace(line), "GEMINI_TELEMETRY_") {
				return true, true, nil
			}
		}
	}
	return found, false, nil
}

func settingsPaths(cwd string) ([]string, error) {
	system := os.Getenv("GEMINI_CLI_SYSTEM_SETTINGS_PATH")
	if system == "" {
		system = "/etc/gemini-cli/settings.json"
		if runtime.GOOS == "darwin" {
			system = "/Library/Application Support/GeminiCli/settings.json"
		}
	}
	defaults := os.Getenv("GEMINI_CLI_SYSTEM_DEFAULTS_PATH")
	if defaults == "" {
		defaults = filepath.Join(filepath.Dir(system), "system-defaults.json")
	}
	home := os.Getenv("GEMINI_CLI_HOME")
	if home == "" {
		var err error
		if home, err = os.UserHomeDir(); err != nil {
			return nil, err
		}
	}
	return []string{system, defaults, filepath.Join(home, ".gemini", "settings.json"), filepath.Join(cwd, ".gemini", "settings.json")}, nil
}
