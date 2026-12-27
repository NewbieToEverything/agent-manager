package opencode

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/hooks"
	"github.com/YoanWai/agent-manager/internal/launch"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

// opencodeShell is the environment the manager runs in.
func opencodeShell(t *testing.T, shell map[string]string) {
	t.Helper()
	for _, name := range []string{"OPENCODE_CONFIG", "OPENCODE_CONFIG_CONTENT", "OPENCODE_CLI_CONFIG_CONTENT",
		"AGENT_MANAGER_ENV_KEYS", "AGENT_MANAGER_USER_OPENCODE_CONFIG", "AGENT_MANAGER_USER_OPENCODE_CONFIG_CONTENT"} {
		t.Setenv(name, shell[name])
	}
	t.Setenv("OPENCODE_CONFIG_DIR", t.TempDir())
}

// launchOpencode is what a launch exports, and the file and the inline config
// OpenCode finds in it, with the manager's own part of each named "ours".
func launchOpencode(t *testing.T, profile map[string]string, model string) (env map[string]string, file, inline string) {
	t.Helper()
	manager := hooks.NewManager(t.TempDir())
	tool := clitest.Load(t, CLI).WithChoice(config.Choice{Model: model})
	// The version check would run a real opencode.
	tool.MinimumVersion = ""
	var err error
	_, env, _, err = launch.Environment(manager, "opencode", tool, "cat", "abcd1234", t.TempDir(), time.Time{}, profile)
	testenv.Must(t, err)
	if file = env["OPENCODE_CONFIG"]; file == filepath.Join(manager.Dir(), "mcp-opencode.json") {
		file = "ours"
	}
	if env["OPENCODE_CONFIG_CONTENT"] == "" {
		return env, file, ""
	}
	var content map[string]any
	testenv.Must(t, json.Unmarshal([]byte(env["OPENCODE_CONFIG_CONTENT"]), &content))
	delete(content, "$schema")
	if servers, _ := content["mcp"].(map[string]any); servers["agent-manager"] != nil {
		content["mcp"] = "ours"
	}
	raw, err := json.Marshal(content)
	testenv.Must(t, err)
	return env, file, string(raw)
}

// OpenCode merges the file OPENCODE_CONFIG names with the config in
// OPENCODE_CONFIG_CONTENT. A launch adds its model and MCP server to them and
// keeps what the user has in either, or a model they define there is gone.
func TestEnvironmentKeepsTheUsersOpencodeConfig(t *testing.T) {
	const file, inline = "OPENCODE_CONFIG", "OPENCODE_CONFIG_CONTENT"
	const theirs = `{"share":"disabled"}`
	for _, tc := range []struct {
		name           string
		shell, profile map[string]string
		model          string
		wantFile       string
		wantInline     string
	}{
		{"nothing of theirs", nil, nil, "", "ours", ""},
		{"a model", nil, nil, "p/big", "ours", `{"model":"p/big"}`},
		{"a profile's file", nil, map[string]string{file: "/work.json"}, "", "/work.json", `{"mcp":"ours"}`},
		{"a profile's file and a model", nil, map[string]string{file: "/work.json"}, "p/big", "/work.json", `{"mcp":"ours","model":"p/big"}`},
		{"a profile's inline config", nil, map[string]string{inline: theirs}, "", "ours", theirs},
		{"a profile's inline config and a model", nil, map[string]string{inline: theirs}, "p/big", "ours", `{"model":"p/big","share":"disabled"}`},
		{"both of a profile's and a model", nil, map[string]string{file: "/work.json", inline: theirs}, "p/big", "/work.json", `{"mcp":"ours","model":"p/big","share":"disabled"}`},
		{"the shell's file", map[string]string{file: "/shell.json"}, nil, "", "/shell.json", `{"mcp":"ours"}`},
		{"the shell's inline config", map[string]string{inline: theirs}, nil, "", "ours", theirs},
		{"both of the shell's and a model", map[string]string{file: "/shell.json", inline: theirs}, nil, "p/big", "/shell.json", `{"mcp":"ours","model":"p/big","share":"disabled"}`},
		{"the shell's file switched off by a profile", map[string]string{file: "/shell.json"}, map[string]string{file: ""}, "", "ours", ""},
		{"another session's", map[string]string{file: "/work.json", inline: theirs, "AGENT_MANAGER_ENV_KEYS": file + " " + inline}, nil, "p/big", "ours", `{"model":"p/big"}`},
		{"a profile's over the shell's", map[string]string{file: "/shell.json", inline: `{"share":"auto"}`}, map[string]string{file: "/work.json", inline: theirs}, "", "/work.json", `{"mcp":"ours","share":"disabled"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opencodeShell(t, tc.shell)
			if _, gotFile, gotInline := launchOpencode(t, tc.profile, tc.model); gotFile != tc.wantFile || gotInline != tc.wantInline {
				t.Fatalf("%s = %q, %s = %q; want %q and %q", file, gotFile, inline, gotInline, tc.wantFile, tc.wantInline)
			}
		})
	}
}

// A session started from inside another gets the config the user's shell has,
// and nothing the launch around it added.
func TestEnvironmentInsideASessionHasTheShellsOpencodeConfig(t *testing.T) {
	opencodeShell(t, map[string]string{"OPENCODE_CONFIG": "/shell.json", "OPENCODE_CONFIG_CONTENT": `{"share":"disabled"}`})
	for _, tc := range []struct{ model, want string }{
		{"p/big", `{"mcp":"ours","model":"p/big","share":"disabled"}`},
		{"p/small", `{"mcp":"ours","model":"p/small","share":"disabled"}`},
		{"", `{"mcp":"ours","share":"disabled"}`},
	} {
		env, file, inline := launchOpencode(t, nil, tc.model)
		if file != "/shell.json" || inline != tc.want {
			t.Fatalf("on model %q the launch gives %q and %q, want /shell.json and %q", tc.model, file, inline, tc.want)
		}
		for name, value := range env {
			t.Setenv(name, value)
		}
		t.Setenv("AGENT_MANAGER_ENV_KEYS", strings.Join(slices.Collect(maps.Keys(env)), " "))
	}
}
