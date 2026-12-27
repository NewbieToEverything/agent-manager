package codex

import (
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/deps"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestCodexDefaults(t *testing.T) {
	cli, err := CLI()
	testenv.Must(t, err)
	clitest.WantField(t, "command", cli.Command, "codex")
	clitest.WantField(t, "minimum_version", cli.MinimumVersion, "0.156.0")
	clitest.WantField(t, "prompt_flag", cli.PromptFlag, "")
	clitest.WantField(t, "session_id_flag", cli.SessionIDFlag, "")
	clitest.WantField(t, "resume_by_id_command", cli.ResumeByIDCommand, "codex resume {id}")
	clitest.WantField(t, "resume_picker_command", cli.ResumePickerCommand, "codex resume")
	clitest.WantField(t, "resume_picker_keys", cli.ResumePickerKeys, "")
	clitest.WantField(t, "revive_command", cli.ReviveCommand, "codex resume --last")
	clitest.WantField(t, "fork_command", cli.ForkCommand, "codex fork {id}")
	clitest.WantField(t, "install", cli.Install, deps.Recipe{
		Unix:    "curl -fsSL https://chatgpt.com/codex/install.sh | sh",
		Windows: "& ([scriptblock]::Create((irm https://chatgpt.com/codex/install.ps1)))",
	})
}
