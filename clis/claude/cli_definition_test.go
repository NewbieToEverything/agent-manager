package claude

import (
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/deps"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestClaudeDefaults(t *testing.T) {
	cli, err := CLI()
	testenv.Must(t, err)
	clitest.WantField(t, "command", cli.Command, "claude")
	clitest.WantField(t, "prompt_flag", cli.PromptFlag, "")
	clitest.WantField(t, "session_id_flag", cli.SessionIDFlag, "--session-id")
	clitest.WantField(t, "resume_by_id_command", cli.ResumeByIDCommand, "claude --resume {id}")
	clitest.WantField(t, "resume_picker_command", cli.ResumePickerCommand, "claude --resume")
	clitest.WantField(t, "resume_picker_keys", cli.ResumePickerKeys, "")
	clitest.WantField(t, "fork_command", cli.ForkCommand, "claude --resume {id} --fork-session --session-id {new_id} --name {name}")
	clitest.WantField(t, "install", cli.Install, deps.Recipe{
		Unix:    "curl -fsSL https://claude.ai/install.sh | bash",
		Windows: "irm https://claude.ai/install.ps1 | iex",
	})
}
