package opencode

import (
	"os"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/mcpreg"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestApplyOpencodeSetsEnvToConfigFile(t *testing.T) {
	t.Setenv("OPENCODE_CONFIG", "")
	t.Setenv("AGENT_MANAGER_ENV_KEYS", "")
	dir := t.TempDir()
	env := map[string]string{}
	command, err := mcpreg.Apply(addMCP, "/opt/bin/agent-manager", dir, "opencode", env)
	testenv.Must(t, err)
	if command != "opencode" {
		t.Fatalf("opencode style should not change the command, got %q", command)
	}
	path := env["OPENCODE_CONFIG"]
	if path == "" {
		t.Fatal("OPENCODE_CONFIG not set")
	}
	content, err := os.ReadFile(path)
	testenv.Must(t, err)
	text := string(content)
	for _, want := range []string{`"/opt/bin/agent-manager"`, `"mcp"`, "{env:AGENT_MANAGER_SESSION_ID}"} {
		if !strings.Contains(text, want) {
			t.Fatalf("config %q missing %q", text, want)
		}
	}
}

// A user's OPENCODE_CONFIG keeps its place and the server joins their inline
// config, which can switch it off. OpenCode takes that with comments and
// trailing commas, expands {file:} in its text, and lets the last permission
// rule that matches win.
func TestApplyOpencodeJoinsTheUsersInlineConfig(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{
		"OPENCODE_CONFIG": "/work/opencode.json",
		"OPENCODE_CONFIG_CONTENT": `{
  // theirs
  "permission": {"bash": {"rm *": "deny", "git *": "allow"}},
  "provider": {"p": {"options": {"apiKey": "{file:~/R&D/key}"}}},
  "mcp": {"servers": {"docs": {"type": "remote"}}, "agent-manager": {"enabled": false},},
}`,
	}
	_, err := mcpreg.Apply(addMCP, "/opt/bin/agent-manager", dir, "opencode", env)
	testenv.Must(t, err)
	if env["OPENCODE_CONFIG"] != "/work/opencode.json" {
		t.Fatalf("OPENCODE_CONFIG = %q, want the user's", env["OPENCODE_CONFIG"])
	}
	want := `{"$schema":"https://opencode.ai/config.json",` +
		`"mcp":{"agent-manager":{"command":["/opt/bin/agent-manager","mcp"],"enabled":false,"environment":{"AGENT_MANAGER_SESSION_ID":"{env:AGENT_MANAGER_SESSION_ID}"},"type":"local"},"servers":{"docs":{"type":"remote"}}},` +
		`"permission":{"bash":{"rm *":"deny","git *":"allow"}},` +
		`"provider":{"p":{"options":{"apiKey":"{file:~/R&D/key}"}}}}`
	if got := env["OPENCODE_CONFIG_CONTENT"]; got != want {
		t.Fatalf("OPENCODE_CONFIG_CONTENT =\n%s\nwant\n%s", got, want)
	}
	if files, _ := os.ReadDir(dir); len(files) != 0 {
		t.Fatalf("wrote %v for a config that travels inline", files)
	}
}
