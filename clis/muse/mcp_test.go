package muse

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/YoanWai/agent-manager/internal/mcpreg"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func readMuseSettings(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	testenv.Must(t, err)
	var settings map[string]any
	testenv.Must(t, json.Unmarshal(data, &settings))
	return settings
}

func museSettingsFixture(t *testing.T, content string) string {
	t.Helper()
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	path := filepath.Join(config, "muse", "settings.json")
	if content != "" {
		testenv.Must(t, os.MkdirAll(filepath.Dir(path), 0o755))
		testenv.Must(t, os.WriteFile(path, []byte(content), 0o600))
	}
	return path
}

var wantMuseEntry = map[string]any{
	"type": "stdio", "command": "/opt/bin/agent-manager", "args": []any{"mcp"}, "mode": "optional",
}

func TestApplyMuseAddsServerAndKeepsSettings(t *testing.T) {
	path := museSettingsFixture(t, `{"schema_version": 1, "theme": "dark",
  "mcpServers": {"github": {"type": "stdio", "command": "npx"}}}`)
	env := map[string]string{}
	command, err := mcpreg.Apply(addMCP, "/opt/bin/agent-manager", t.TempDir(), "muse", env)
	testenv.Must(t, err)
	if command != "muse" || len(env) != 0 {
		t.Fatalf("command = %q, env = %v; want both untouched", command, env)
	}
	settings := readMuseSettings(t, path)
	if settings["theme"] != "dark" || settings["schema_version"] != float64(1) {
		t.Fatalf("settings = %v, want the user's keys kept", settings)
	}
	servers := settings["mcpServers"].(map[string]any)
	if fmt.Sprint(servers["github"]) != fmt.Sprint(map[string]any{"type": "stdio", "command": "npx"}) {
		t.Fatalf("github server = %v, want it kept", servers["github"])
	}
	if fmt.Sprint(servers["agent-manager"]) != fmt.Sprint(wantMuseEntry) {
		t.Fatalf("agent-manager server = %v, want %v", servers["agent-manager"], wantMuseEntry)
	}
	// Windows has no POSIX permission bits to keep.
	if runtime.GOOS == "windows" {
		return
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("settings mode = %v, err = %v; want 0600 kept", info.Mode().Perm(), err)
	}
}

func TestApplyMuseCreatesSettings(t *testing.T) {
	path := museSettingsFixture(t, "")
	if _, err := mcpreg.Apply(addMCP, "/opt/bin/agent-manager", t.TempDir(), "muse", map[string]string{}); err != nil {
		t.Fatal(err)
	}
	settings := readMuseSettings(t, path)
	servers := settings["mcpServers"].(map[string]any)
	if settings["schema_version"] != float64(1) || fmt.Sprint(servers["agent-manager"]) != fmt.Sprint(wantMuseEntry) {
		t.Fatalf("settings = %v", settings)
	}
}

// Muse drops every server when both spellings are present.
func TestApplyMuseKeepsTheLegacyServersKey(t *testing.T) {
	path := museSettingsFixture(t, `{"mcp_servers": {"github": {"command": "npx"}}}`)
	if _, err := mcpreg.Apply(addMCP, "/opt/bin/agent-manager", t.TempDir(), "muse", map[string]string{}); err != nil {
		t.Fatal(err)
	}
	settings := readMuseSettings(t, path)
	if _, both := settings["mcpServers"]; both {
		t.Fatalf("settings = %v, want no mcpServers next to mcp_servers", settings)
	}
	servers := settings["mcp_servers"].(map[string]any)
	if servers["github"] == nil || fmt.Sprint(servers["agent-manager"]) != fmt.Sprint(wantMuseEntry) {
		t.Fatalf("mcp_servers = %v", servers)
	}
}

// A dotfiles manager may link settings.json into its own repo.
func TestApplyMuseWritesThroughASymlinkedSettingsFile(t *testing.T) {
	path := museSettingsFixture(t, "")
	target := filepath.Join(t.TempDir(), "settings.json")
	testenv.Must(t, os.WriteFile(target, []byte(`{"theme": "dark"}`), 0o600))
	testenv.Must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	testenv.Must(t, os.Symlink(target, path))
	if _, err := mcpreg.Apply(addMCP, "/opt/bin/agent-manager", t.TempDir(), "muse", map[string]string{}); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("settings path mode = %v, err = %v; want the symlink kept", info.Mode(), err)
	}
	settings := readMuseSettings(t, target)
	servers := settings["mcpServers"].(map[string]any)
	if settings["theme"] != "dark" || fmt.Sprint(servers["agent-manager"]) != fmt.Sprint(wantMuseEntry) {
		t.Fatalf("linked settings = %v", settings)
	}
}

func TestApplyMuseRefusesUnreadableSettings(t *testing.T) {
	const content = "{ not json"
	path := museSettingsFixture(t, content)
	if _, err := mcpreg.Apply(addMCP, "/opt/bin/agent-manager", t.TempDir(), "muse", map[string]string{}); err == nil {
		t.Fatal("expected an error for settings that do not parse")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != content {
		t.Fatalf("settings = %q, err = %v; want them left untouched", data, err)
	}
}
