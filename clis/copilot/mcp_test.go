package copilot

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/mcpreg"
	"github.com/YoanWai/agent-manager/internal/testenv"
	"github.com/YoanWai/agent-manager/internal/tmux"
)

func TestApplyCopilotWritesConfigAndFlag(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{}
	command, err := mcpreg.Apply(addMCP, "/opt/bin/agent-manager", dir, "copilot", env)
	testenv.Must(t, err)
	path := filepath.Join(dir, "mcp-copilot.json")
	if want := "copilot --additional-mcp-config " + tmux.ShellQuote("@"+path); command != want {
		t.Fatalf("command = %q want %q", command, want)
	}
	content, err := os.ReadFile(path)
	testenv.Must(t, err)
	var parsed map[string]map[string]struct {
		Type    string   `json:"type"`
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}
	testenv.Must(t, json.Unmarshal(content, &parsed))
	server := parsed["mcpServers"]["agent-manager"]
	if server.Type != "local" || server.Command != "/opt/bin/agent-manager" || len(server.Args) != 1 || server.Args[0] != "mcp" {
		t.Fatalf("server = %+v", server)
	}
	if len(env) != 0 {
		t.Fatalf("env = %v, want untouched", env)
	}
}

func TestApplyCopilotFailsWhenTheConfigCannotBeWritten(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "file")
	testenv.Must(t, os.WriteFile(blocker, nil, 0o644))
	command, err := mcpreg.Apply(addMCP, "/opt/bin/agent-manager", filepath.Join(blocker, "hooks"), "copilot", map[string]string{})
	if err == nil || strings.Contains(command, "--additional-mcp-config") {
		t.Fatalf("Apply = %q, %v; want an error and no flag", command, err)
	}
}
