//go:build !windows

package copilot

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/sessionreport"
	"github.com/YoanWai/agent-manager/internal/testenv"
	"github.com/YoanWai/agent-manager/internal/tmux"
)

func TestCopilotLoadsAPluginForTheLaunch(t *testing.T) {
	target := clitest.Target(t)
	command, err := addPlugin(target, "copilot --resume abc", map[string]string{})
	testenv.Must(t, err)
	dir := filepath.Join(target.HooksDir, "agent-manager-copilot")
	if want := "copilot --resume abc --plugin-dir " + tmux.ShellQuote(dir); command != want {
		t.Fatalf("command = %q, want %q", command, want)
	}
	var manifest struct {
		Name string `json:"name"`
	}
	raw, err := os.ReadFile(filepath.Join(dir, "plugin.json"))
	testenv.Must(t, err)
	if err := json.Unmarshal(raw, &manifest); err != nil || manifest.Name != "agent-manager" {
		t.Fatalf("plugin.json = %+v %v", manifest, err)
	}
	var parsed struct {
		Version int `json:"version"`
		Hooks   map[string][]struct {
			Type string `json:"type"`
			Bash string `json:"bash"`
		} `json:"hooks"`
	}
	raw, err = os.ReadFile(filepath.Join(dir, "hooks", "hooks.json"))
	testenv.Must(t, err)
	testenv.Must(t, json.Unmarshal(raw, &parsed))
	if parsed.Version != 1 || len(parsed.Hooks) != 2 {
		t.Fatalf("hooks.json = %+v", parsed)
	}
	for _, event := range []string{"sessionStart", "userPromptSubmitted"} {
		handlers := parsed.Hooks[event]
		if len(handlers) != 1 || handlers[0].Type != "command" || handlers[0].Bash != sessionreport.HookCommand(target, "sessionId")+" --unless agentId" {
			t.Fatalf("%s = %+v, want our one handler", event, handlers)
		}
	}
}

func TestCopilotFailsWhenThePluginCannotBeWritten(t *testing.T) {
	target := clitest.Target(t)
	blocker := filepath.Join(target.HooksDir, "file")
	testenv.Must(t, os.WriteFile(blocker, nil, 0o644))
	target.HooksDir = filepath.Join(blocker, "hooks")
	if command, err := addPlugin(target, "copilot", map[string]string{}); err == nil || strings.Contains(command, "--plugin-dir") {
		t.Fatalf("addPlugin = %q, %v; want an error and no flag", command, err)
	}
}
