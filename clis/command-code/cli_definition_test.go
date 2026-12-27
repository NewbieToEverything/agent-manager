package commandcode

import (
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/deps"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestCommandCodeDefaults(t *testing.T) {
	cli, err := CLI()
	testenv.Must(t, err)
	clitest.WantField(t, "command", cli.Command, "cmd")
	clitest.WantField(t, "not_on_windows", cli.NotOnWindows, "its binary is named cmd, which Windows resolves to cmd.exe")
	clitest.WantField(t, "prompt_flag", cli.PromptFlag, "")
	clitest.WantField(t, "session_id_flag", cli.SessionIDFlag, "")
	clitest.WantField(t, "resume_by_id_command", cli.ResumeByIDCommand, "cmd --session {id}")
	clitest.WantField(t, "resume_picker_command", cli.ResumePickerCommand, "cmd --resume")
	clitest.WantField(t, "resume_picker_keys", cli.ResumePickerKeys, "")
	clitest.WantField(t, "revive_command", cli.ReviveCommand, "cmd --continue")
	clitest.WantField(t, "fork_command", cli.ForkCommand, "cmd --session {id} --fork-session --name {name}")
	clitest.WantField(t, "turn_end", cli.TurnEnd, `^\s*✻ (?:Thought|Worked) for [\dhms. ]+.*$`)
	clitest.WantField(t, "composer_placeholder", cli.ComposerPlaceholder, "Ask your question...")
	clitest.WantField(t, "install", cli.Install, deps.Recipe{NPM: "command-code"})
}
