package grok

import (
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/deps"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestGrokDefaults(t *testing.T) {
	cli, err := CLI()
	testenv.Must(t, err)
	clitest.WantField(t, "command", cli.Command, "grok")
	clitest.WantField(t, "prompt_flag", cli.PromptFlag, "")
	clitest.WantField(t, "session_id_flag", cli.SessionIDFlag, "--session-id")
	clitest.WantField(t, "resume_by_id_command", cli.ResumeByIDCommand, "grok --resume {id}")
	clitest.WantField(t, "resume_picker_command", cli.ResumePickerCommand, "grok")
	clitest.WantField(t, "resume_picker_keys", cli.ResumePickerKeys, "")
	clitest.WantField(t, "revive_command", cli.ReviveCommand, "grok --continue")
	clitest.WantField(t, "fork_command", cli.ForkCommand, "grok --resume {id} --fork-session --session-id {new_id}")
	clitest.WantField(t, "activity_cutoff", cli.ActivityCutoff, `(?m)^(?:\s*│ )?❯`)
	if !strings.Contains(cli.ChromeLine, "Help improve Grok") {
		t.Errorf("chrome_line missing the opt-in card: %q", cli.ChromeLine)
	}
	clitest.WantField(t, "trailing_note", cli.TrailingNote, "^Worked for ")
	clitest.WantField(t, "fits_height", cli.FitsHeight, true)
	clitest.WantField(t, "install", cli.Install, deps.Recipe{
		Unix:    "curl -fsSL https://x.ai/cli/install.sh | bash",
		Windows: "irm https://x.ai/cli/install.ps1 | iex",
	})
}
