package opencode

import (
	"reflect"
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/deps"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestOpencodeDefaults(t *testing.T) {
	cli, err := CLI()
	testenv.Must(t, err)
	clitest.WantField(t, "minimum_version", cli.MinimumVersion, "2.0.4")
	clitest.WantField(t, "prompt_flag", cli.PromptFlag, "--prompt")
	clitest.WantField(t, "session_id_flag", cli.SessionIDFlag, "")
	clitest.WantField(t, "resume_by_id_command", cli.ResumeByIDCommand, "opencode --standalone --session {id}")
	// opencode's picker only exists inside the running TUI, so its default
	// pairs the plain launch with the shortcut the manager types at the
	// composer instead of a command-line picker.
	clitest.WantField(t, "resume_picker_command", cli.ResumePickerCommand, cli.Command)
	clitest.WantField(t, "resume_picker_keys", cli.ResumePickerKeys, "/sessions")
	clitest.WantField(t, "fork_command", cli.ForkCommand, "opencode --standalone --session {new_id}")
	clitest.WantField(t, "input_prefix", cli.InputPrefix, `(?m)^\s*┃`)
	clitest.WantField(t, "install", cli.Install, deps.Recipe{
		Unix:       "curl -fsSL https://opencode.ai/v2/install | bash",
		UnixRun:    "curl -fsSL https://opencode.ai/v2/install | bash -s -- --no-modify-path",
		UnixLeaves: "$HOME/.opencode/bin/opencode",
		WindowsNPM: "@opencode/cli",
	})
}

// OpenCode reads the model from inline config, so no launch line carries
// it, and any quote in the model stays inside the JSON string.
func TestWithChoicePutsOpencodesModelInTheEnvironment(t *testing.T) {
	base, err := CLI()
	testenv.Must(t, err)
	chosen := base.WithChoice(config.Choice{Model: `opencode/big-pickle"x`})
	want := map[string]string{"OPENCODE_CONFIG_CONTENT": `{"model":"opencode/big-pickle\"x"}`}
	if !reflect.DeepEqual(chosen.Env, want) {
		t.Fatalf("env = %v, want %v", chosen.Env, want)
	}
	if chosen.Command != base.Command || chosen.ResumeByIDCommand != base.ResumeByIDCommand || chosen.ForkCommand != base.ForkCommand {
		t.Fatalf("the model reached a launch line: %+v", chosen)
	}
	if plain := base.WithChoice(config.Choice{}); plain.Env != nil {
		t.Fatalf("no model chosen, env = %v", plain.Env)
	}
}
