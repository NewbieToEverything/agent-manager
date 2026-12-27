package config

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestANameDefinedAsBothACLIAndAToolFailsToLoad(t *testing.T) {
	_, err := New(map[string]CLI{"terminal": {Command: "zsh"}})
	if err == nil || !strings.Contains(err.Error(), `"terminal"`) {
		t.Fatalf("New = %v, want a duplicate-name error naming terminal", err)
	}
}

func TestABlockInTheWrongRegistryFailsToLoad(t *testing.T) {
	var tools struct {
		Tools map[string]Tool `toml:"tools"`
	}
	_, underTools := ReadCLI("[tools.crush]\ncommand = \"crush\"\n", Adapter{})
	onATool := decodeKnown("[tools.terminal]\ncommand = \"\"\nsession_id_flag = \"crush\"\n", &tools)
	for _, tc := range []struct {
		name string
		err  error
		key  string
	}{
		{"a CLI under tools", underTools, "tools.crush"},
		{"a CLI field on a tool", onATool, "tools.terminal.session_id_flag"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.err == nil || !strings.Contains(tc.err.Error(), tc.key) {
				t.Fatalf("load = %v, want an error naming %s", tc.err, tc.key)
			}
		})
	}
}

// Rows store the tool name, so a terminal row written before the split
// must still launch and read as the terminal.
func TestAStoredTerminalRowStillResolves(t *testing.T) {
	cfg, err := New(nil)
	testenv.Must(t, err)
	if !cfg.IsTool("terminal") {
		t.Fatal("a terminal row must read as a tool")
	}
	pane, known := cfg.Pane("terminal")
	if !known || pane.Command != "" || pane.DefaultStatus != "idle" || pane.InputPrefix == "" {
		t.Fatalf("Pane(terminal) = %+v %v, want the terminal on $SHELL with its prompt row", pane, known)
	}
	name, terminal := cfg.Terminal()
	if name != "terminal" || terminal.Command != "" {
		t.Fatalf("Terminal() = %q %+v, want the terminal block on $SHELL", name, terminal)
	}
	if _, known := cfg.Pane("removed-cli"); known {
		t.Fatal("a name in neither registry must not resolve")
	}
}

func TestToolNamesAreSorted(t *testing.T) {
	cfg := Config{Tools: map[string]Tool{"zeta": {}, "terminal": {}, "alpha": {}}}
	for range 5 {
		if names := cfg.ToolNames(); !slices.Equal(names, []string{"alpha", "terminal", "zeta"}) {
			t.Fatalf("ToolNames = %v", names)
		}
	}
}

func TestApplyDefaults(t *testing.T) {
	var cfg Config
	cfg.applyDefaults()
	if cfg.CLIs == nil || cfg.Tools == nil {
		t.Fatal("both registries should be non-nil after defaults")
	}
}

// A choice puts its flags on every line that launches the tool, quoted for
// the shell, and changes nothing else: the status rules stay the tool's.
func TestWithChoiceFlagsEveryLaunchLine(t *testing.T) {
	base := CLI{
		Command: "acme", ReviveCommand: "acme --continue", ResumeByIDCommand: "acme --session {id}",
		ResumePickerCommand: "acme --resume", ForkCommand: "acme --fork {id}", SessionIDFlag: "--session-id",
		ModelArgs: "--model {model}", EffortArgs: "--thinking {effort}",
		ActivityCutoff: "^>", Rules: []Rule{{State: "working", Pattern: "busy"}},
	}
	chosen := base.WithChoice(Choice{Model: "openai-codex/gpt-6-sol", Effort: "it's high"})
	// The pane shell is PowerShell on Windows, which doubles a quote inside
	// a single-quoted string.
	suffix := ` --model 'openai-codex/gpt-6-sol' --thinking 'it'\''s high'`
	if runtime.GOOS == "windows" {
		suffix = ` --model 'openai-codex/gpt-6-sol' --thinking 'it''s high'`
	}
	for _, tc := range []struct{ field, base, got string }{
		{"command", base.Command, chosen.Command},
		{"revive_command", base.ReviveCommand, chosen.ReviveCommand},
		{"resume_by_id_command", base.ResumeByIDCommand, chosen.ResumeByIDCommand},
		{"resume_picker_command", base.ResumePickerCommand, chosen.ResumePickerCommand},
		{"fork_command", base.ForkCommand, chosen.ForkCommand},
	} {
		if want := tc.base + suffix; tc.got != want {
			t.Errorf("%s = %q, want %q", tc.field, tc.got, want)
		}
	}
	if !reflect.DeepEqual(chosen.Rules, base.Rules) || chosen.ActivityCutoff != base.ActivityCutoff || chosen.SessionIDFlag != base.SessionIDFlag {
		t.Errorf("the choice changed how the screen is read:\n%+v\n%+v", chosen, base)
	}
}

func TestWithChoicePlacesFlagsAtTheChoiceMark(t *testing.T) {
	chosen := CLI{
		Command: "acme --cli", ResumePickerCommand: "acme --cli {choice} sessions browse",
		ProfileArgs: "-p {profile}", ModelArgs: "--provider {provider} -m {model}", EffortArgs: "--reasoning {effort}",
	}.WithChoice(Choice{Provider: "xai-oauth", Model: "grok-4.6", Effort: "high", Profile: "work"})
	flags := ` -p 'work' --provider 'xai-oauth' -m 'grok-4.6' --reasoning 'high'`
	if want := "acme --cli" + flags; chosen.Command != want {
		t.Errorf("command = %q, want %q", chosen.Command, want)
	}
	if want := "acme --cli" + flags + " sessions browse"; chosen.ResumePickerCommand != want {
		t.Errorf("resume_picker_command = %q, want %q", chosen.ResumePickerCommand, want)
	}
	if chosen.ForkCommand != "" {
		t.Errorf("fork_command = %q, want empty like the CLI's own", chosen.ForkCommand)
	}
	for line, want := range map[string]string{
		"cli {choice}":     "cli -m 'x'",
		"cli{choice} sub":  "cli -m 'x' sub",
		"cli {choice} sub": "cli -m 'x' sub",
	} {
		if got := placeChoice(line, " -m 'x'"); got != want {
			t.Errorf("placeChoice(%q) = %q, want %q", line, got, want)
		}
	}
}

func TestWithChoicePutsTheModelInTheEnvironment(t *testing.T) {
	base := CLI{Command: "acme", ResumeByIDCommand: "acme --session {id}", ForkCommand: "acme --session {new_id}", ModelEnv: `ACME_CONFIG={"model":{model}}`}
	chosen := base.WithChoice(Choice{Model: `acme/big-pickle"x`})
	want := map[string]string{"ACME_CONFIG": `{"model":"acme/big-pickle\"x"}`}
	if !reflect.DeepEqual(chosen.Env, want) {
		t.Fatalf("env = %v, want %v", chosen.Env, want)
	}
	if chosen.Command != base.Command || chosen.ResumeByIDCommand != base.ResumeByIDCommand || chosen.ForkCommand != base.ForkCommand {
		t.Fatalf("the model reached a launch line: %+v", chosen)
	}
	if plain := base.WithChoice(Choice{}); plain.Env != nil {
		t.Fatalf("no model chosen, env = %v", plain.Env)
	}
}

// Under go test, Dir stays in a temp directory. os.UserConfigDir ignores
// XDG_CONFIG_HOME on macOS, and a test that resolved there would open the
// user's state.db.
func TestDirStaysOutOfTheUserConfigUnderTest(t *testing.T) {
	if !testing.Testing() {
		t.Fatal("Dir was not read from a test binary")
	}
	got, err := Dir()
	testenv.Must(t, err)
	if !pathInside(got, os.TempDir()) {
		t.Fatalf("Dir() = %q, outside %q", got, os.TempDir())
	}
	home, err := os.UserHomeDir()
	testenv.Must(t, err)
	configBase, err := os.UserConfigDir()
	testenv.Must(t, err)
	banned := []string{
		configBase,
		filepath.Join(home, ".config"),
		filepath.Join(home, "Library", "Application Support"),
	}
	for _, dir := range banned {
		if pathInside(got, dir) {
			t.Fatalf("Dir() = %q, under the real config dir %q", got, dir)
		}
	}
}

func TestDirHonorsOverrideThenXDGThenUserConfig(t *testing.T) {
	override := t.TempDir()
	xdg := t.TempDir()
	t.Setenv("AGENT_MANAGER_CONFIG_DIR", override)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	got, err := Dir()
	if err != nil || got != override {
		t.Fatalf("Dir() = %q, %v; want the override %q", got, err, override)
	}

	t.Setenv("AGENT_MANAGER_CONFIG_DIR", "")
	got, err = Dir()
	want := filepath.Join(xdg, "agent-manager")
	if err != nil || got != want {
		t.Fatalf("Dir() = %q, %v; want %q", got, err, want)
	}

	t.Setenv("XDG_CONFIG_HOME", "relative")
	if _, err = Dir(); err == nil || !strings.Contains(err.Error(), "path in $XDG_CONFIG_HOME is relative") {
		t.Fatalf("relative XDG_CONFIG_HOME: %v", err)
	}

	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if runtime.GOOS == "windows" {
		appData := filepath.Join(home, "AppData")
		testenv.Must(t, os.MkdirAll(appData, 0o755))
		t.Setenv("APPDATA", appData)
		t.Setenv("AppData", appData)
	}
	got, err = Dir()
	base, berr := os.UserConfigDir()
	if berr != nil {
		t.Fatal(berr)
	}
	want = filepath.Join(base, "agent-manager")
	if err != nil || got != want {
		t.Fatalf("Dir() = %q, %v; want %q", got, err, want)
	}
	if got == testConfigDir {
		t.Fatalf("Dir() used the test directory %q for a home the test chose", got)
	}
}

func pathInside(path, dir string) bool {
	return dirInside(path, dir)
}
