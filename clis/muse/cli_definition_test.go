package muse

import (
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/deps"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestMuseDefaults(t *testing.T) {
	cli, err := CLI()
	testenv.Must(t, err)
	clitest.WantField(t, "command", cli.Command, "muse")
	clitest.WantField(t, "prompt_flag", cli.PromptFlag, "")
	clitest.WantField(t, "session_id_flag", cli.SessionIDFlag, "")
	clitest.WantField(t, "resume_by_id_command", cli.ResumeByIDCommand, "muse resume {id}")
	clitest.WantField(t, "resume_picker_command", cli.ResumePickerCommand, "muse resume")
	clitest.WantField(t, "fork_keys", cli.ForkKeys, "/fork")
	clitest.WantField(t, "fork_command", cli.ForkCommand, "muse resume {new_id}")
	clitest.WantField(t, "install", cli.Install, deps.Recipe{
		Unix:    "curl -fsSL https://dev.meta.ai/install.sh | bash",
		Windows: "irm https://dev.meta.ai/install.ps1 | iex",
	})
}
