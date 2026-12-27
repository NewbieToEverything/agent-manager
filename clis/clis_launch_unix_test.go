//go:build !windows

package clis

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/hooks"
	"github.com/YoanWai/agent-manager/internal/launch"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

// Prepare and MCP are the steps meant to write a CLI's own config.
func wired(cli config.CLI) config.CLI {
	cli.Command, cli.MinimumVersion = "cat", ""
	cli.Prepare, cli.MCP = nil, nil
	return cli
}

// No launch writes a file the user or a CLI owns. Every shipped tool is
// wired under a home that holds each CLI's own settings, and afterwards
// only the hooks directory has changed.
func TestNoLaunchWritesOutsideTheHooksDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, variable := range []string{"GEMINI_CLI_HOME", "GROK_HOME", "HERMES_HOME", "OPENCODE_CLI_CONFIG_CONTENT", "OPENCODE_CONFIG_DIR", "XDG_CONFIG_HOME", "GEMINI_CLI_SYSTEM_DEFAULTS_PATH"} {
		t.Setenv(variable, "")
	}
	t.Setenv("GEMINI_CLI_SYSTEM_SETTINGS_PATH", filepath.Join(home, "system", "settings.json"))
	cwd := filepath.Join(home, "project")
	for _, path := range []string{
		".gemini/settings.json", ".gemini/config/hooks.json", ".grok/config.toml", ".commandcode/settings.json",
		".hermes/config.yaml", ".codex/config.toml", ".config/opencode/cli.json", ".pi/agent/settings.json",
		".omp/agent/config.yml", ".claude/settings.json", "project/.gemini/settings.json",
	} {
		testenv.WriteFile(t, filepath.Join(home, path), "{}", time.Now())
	}
	before := filesUnder(t, home)
	manager := hooks.NewManager(filepath.Join(home, ".config", "agent-manager"))
	hooksDir := manager.Dir()
	cfg, err := Default()
	testenv.Must(t, err)
	for name, cli := range cfg.CLIs {
		if _, _, _, err := launch.Environment(manager, name, wired(cli), "cat", "abcd1234", cwd, time.Time{}, nil); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	after := filesUnder(t, home)
	for path, stamp := range after {
		if strings.HasPrefix(path, hooksDir+string(filepath.Separator)) || path == hooksDir || strings.HasPrefix(hooksDir, path+string(filepath.Separator)) {
			continue
		}
		if was, existed := before[path]; !existed || was != stamp {
			t.Errorf("a launch wrote %s", path)
		}
	}
	for path := range before {
		if _, kept := after[path]; !kept {
			t.Errorf("a launch removed %s", path)
		}
	}
}

func filesUnder(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		stamp := info.ModTime().Format(time.RFC3339Nano) + " " + info.Mode().String()
		if !entry.IsDir() {
			content, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			stamp += " " + string(content)
		}
		files[path] = stamp
		return nil
	})
	testenv.Must(t, err)
	return files
}

func TestCLIsWithNoReportLeaveTheLaunchAlone(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfg, err := Default()
	testenv.Must(t, err)
	for name, cli := range cfg.CLIs {
		if cli.Report != nil {
			continue
		}
		manager := hooks.NewManager(t.TempDir())
		tool := wired(cli)
		tool.StatusHooks = nil
		command, env, _, err := launch.Environment(manager, name, tool, "cat --resume x", "abcd1234", t.TempDir(), time.Time{}, nil)
		testenv.Must(t, err)
		untouched, _, _, err := launch.Environment(manager, name, config.CLI{}, "cat --resume x", "abcd1234", t.TempDir(), time.Time{}, nil)
		testenv.Must(t, err)
		if command != untouched || !maps.Equal(env, map[string]string{hooks.EnvSessionID: "abcd1234", hooks.EnvLaunch: "0"}) {
			t.Fatalf("%s launches as %q %v, want %q", name, command, env, untouched)
		}
		if entries, _ := os.ReadDir(manager.Dir()); len(entries) != 0 {
			t.Fatalf("%s wrote %v", name, entries)
		}
	}
	if entries, _ := os.ReadDir(home); len(entries) != 0 {
		t.Fatalf("a CLI with no report touched the home: %v", entries)
	}
}
