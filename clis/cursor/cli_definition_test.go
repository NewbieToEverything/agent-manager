package cursor

import (
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/deps"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestCursorDefaults(t *testing.T) {
	cli, err := CLI()
	testenv.Must(t, err)
	clitest.WantField(t, "command", cli.Command, "cursor-agent")
	clitest.WantField(t, "prompt_flag", cli.PromptFlag, "")
	clitest.WantField(t, "session_id_flag", cli.SessionIDFlag, "")
	clitest.WantField(t, "resume_by_id_command", cli.ResumeByIDCommand, "cursor-agent --resume {id}")
	clitest.WantField(t, "resume_picker_command", cli.ResumePickerCommand, "cursor-agent ls")
	clitest.WantField(t, "resume_picker_keys", cli.ResumePickerKeys, "")
	clitest.WantField(t, "revive_command", cli.ReviveCommand, "cursor-agent --continue")
	clitest.WantField(t, "fork_command", cli.ForkCommand, "")
	clitest.WantField(t, "fork_keys", cli.ForkKeys, "")
	clitest.WantField(t, "catalog_command", cli.CatalogCommand, "cursor-agent acp")
	clitest.WantField(t, "model_args", cli.ModelArgs, "--model {model}")
	clitest.WantField(t, "effort_args", cli.EffortArgs, "")
	clitest.WantField(t, "default_status", cli.DefaultStatus, "idle")
	clitest.WantField(t, "turn_end", cli.TurnEnd, "")
	clitest.WantField(t, "install", cli.Install, deps.Recipe{
		Unix:    "curl https://cursor.com/install -fsS | bash",
		Windows: "irm 'https://cursor.com/install?win32=true' | iex",
	})
}
