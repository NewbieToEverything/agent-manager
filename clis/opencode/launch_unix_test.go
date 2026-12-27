//go:build !windows

package opencode

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/testenv"
	"github.com/YoanWai/agent-manager/internal/tmux"
)

func TestOpencodeLoadsACLIPluginThroughItsEnvironment(t *testing.T) {
	t.Setenv("OPENCODE_CLI_CONFIG_CONTENT", "")
	t.Setenv("OPENCODE_CONFIG_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", t.TempDir())
	target := clitest.Target(t)
	env := map[string]string{}
	command, err := addPlugin(target, "opencode --session x", env)
	testenv.Must(t, err)
	if command != "opencode --session x" {
		t.Fatalf("command = %q, want it untouched", command)
	}
	dir := filepath.Join(target.HooksDir, "agent-manager-opencode")
	if got, want := env["OPENCODE_CLI_CONFIG_CONTENT"], `{"plugins":["file://`+dir+`"]}`; got != want {
		t.Fatalf("OPENCODE_CLI_CONFIG_CONTENT = %s, want %s", got, want)
	}
	clitest.WantGenerated(t, filepath.Join(dir, "tui.ts"), testenv.JSONString(clitest.OddExe), `"--tool", "acme"`, "info.parentID", `from "@opencode/plugin/tui"`, "context.ui.router.current()")
}

// opencode takes the plugin list in the variable over the one in cli.json
// rather than adding to it, so the user's own list rides along: from the
// variable when they set one that lists plugins, and from the file
// otherwise, with the rest of the variable kept.
func TestOpencodeKeepsTheUsersOwnCLIPlugins(t *testing.T) {
	t.Setenv("OPENCODE_CONFIG_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	testenv.WriteFile(t, filepath.Join(home, ".config", "opencode", "cli.json"), "{\n  // theirs\n  \"plugins\": [\"opencode-acme\", {\"package\": \"./status\",},],\n  \"theme\": \"dark\",\n}", time.Now())
	for inline, want := range map[string]string{
		"":                  `{"plugins":["opencode-acme",{"package":"./status"},"file://DIR"]}`,
		"null":              `{"plugins":["opencode-acme",{"package":"./status"},"file://DIR"]}`,
		`{"theme":"light"}`: `{"plugins":["opencode-acme",{"package":"./status"},"file://DIR"],"theme":"light"}`,
		`{"plugins":["-opencode.notifications"]}`: `{"plugins":["-opencode.notifications","file://DIR"]}`,
	} {
		t.Setenv("OPENCODE_CLI_CONFIG_CONTENT", inline)
		target := clitest.Target(t)
		env := map[string]string{}
		if _, err := addPlugin(target, "opencode", env); err != nil {
			t.Fatal(err)
		}
		want = strings.ReplaceAll(want, "DIR", filepath.Join(target.HooksDir, "agent-manager-opencode"))
		if got := env["OPENCODE_CLI_CONFIG_CONTENT"]; got != want {
			t.Errorf("with %q: OPENCODE_CLI_CONFIG_CONTENT = %s, want %s", inline, got, want)
		}
	}
}

func TestOpencodeSaysWhenItsSettingsCannotBeRead(t *testing.T) {
	t.Setenv("OPENCODE_CLI_CONFIG_CONTENT", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	dir := t.TempDir()
	t.Setenv("OPENCODE_CONFIG_DIR", dir)
	testenv.WriteFile(t, filepath.Join(dir, "cli.json"), `{"plugins": [1}`, time.Now())
	env := map[string]string{}
	command, err := addPlugin(clitest.Target(t), "opencode", env)
	testenv.Must(t, err)
	if _, set := env["OPENCODE_CLI_CONFIG_CONTENT"]; set {
		t.Fatalf("OPENCODE_CLI_CONFIG_CONTENT set to %s", env["OPENCODE_CLI_CONFIG_CONTENT"])
	}
	if !strings.Contains(command, "will not report conversation switches") || !strings.Contains(command, "cli.json") || !strings.HasSuffix(command, "; opencode") {
		t.Fatalf("command = %q", command)
	}
}

func TestOpencodePluginReportsSwitchesAndRetriesFailedReports(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	t.Setenv("OPENCODE_CLI_CONFIG_CONTENT", "")
	t.Setenv("OPENCODE_CONFIG_DIR", t.TempDir())
	target := clitest.Target(t)
	reports := filepath.Join(target.HooksDir, "reports")
	retry := filepath.Join(target.HooksDir, "retry")
	target.Exe = filepath.Join(target.HooksDir, "report.sh")
	script := "#!/bin/sh\nif [ \"$5\" = second ] && [ ! -e " + tmux.ShellQuote(retry) + " ]; then touch " + tmux.ShellQuote(retry) + "; exit 1; fi\nprintf '%s\\n' \"$5\" >> " + tmux.ShellQuote(reports) + "\n"
	testenv.Must(t, os.WriteFile(target.Exe, []byte(script), 0o755))
	if _, err := addPlugin(target, "opencode", map[string]string{}); err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile(filepath.Join(target.HooksDir, "agent-manager-opencode", "tui.ts"))
	testenv.Must(t, err)
	runnable := strings.Replace(string(source), `import { Plugin } from "@opencode/plugin/tui";`, "const Plugin = { define: (plugin) => plugin };", 1)
	testenv.WriteFile(t, filepath.Join(target.HooksDir, "plugin.mjs"), strings.ReplaceAll(runnable, "context: any", "context"), time.Now())
	check := `import plugin from './plugin.mjs';
import { readFileSync } from 'node:fs';
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
let route = { type: 'session', sessionID: 'first' };
const dispose = plugin.setup({
  ui: { router: { current: () => route } },
  data: { session: { get: id => ({ parentID: id === 'child' ? 'first' : undefined }) } },
});
const reports = () => readFileSync(REPORTS, 'utf8').trim().split('\n');
const waitFor = async expected => {
  const deadline = Date.now() + 3000;
  while (JSON.stringify(reports()) !== JSON.stringify(expected)) {
    if (Date.now() > deadline) throw new Error(JSON.stringify(reports()));
    await sleep(50);
  }
};
await waitFor(['first']);
route = { type: 'session', sessionID: 'second' };
await waitFor(['first', 'second']);
route = { type: 'session', sessionID: 'child' };
await sleep(300);
route = { type: 'session', sessionID: 'third' };
await waitFor(['first', 'second', 'third']);
dispose();
route = { type: 'session', sessionID: 'fourth' };
await sleep(300);
if (JSON.stringify(reports()) !== JSON.stringify(['first', 'second', 'third'])) {
  throw new Error(JSON.stringify(reports()));
}
`
	path := filepath.Join(target.HooksDir, "check.mjs")
	testenv.WriteFile(t, path, strings.ReplaceAll(check, "REPORTS", testenv.JSONString(reports)), time.Now())
	if out, err := exec.Command(node, path).CombinedOutput(); err != nil {
		t.Fatalf("plugin failed: %v\n%s", err, out)
	}
}
