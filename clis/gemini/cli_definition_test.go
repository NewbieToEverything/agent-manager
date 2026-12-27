package gemini

import (
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/deps"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestGeminiDefaults(t *testing.T) {
	cli, err := CLI()
	testenv.Must(t, err)
	clitest.WantField(t, "command", cli.Command, "gemini")
	clitest.WantField(t, "prompt_flag", cli.PromptFlag, "")
	clitest.WantField(t, "session_id_flag", cli.SessionIDFlag, "--session-id")
	clitest.WantField(t, "resume_by_id_command", cli.ResumeByIDCommand, "gemini --resume {id}")
	clitest.WantField(t, "resume_picker_command", cli.ResumePickerCommand, "gemini -i /resume")
	clitest.WantField(t, "resume_picker_keys", cli.ResumePickerKeys, "")
	clitest.WantField(t, "revive_command", cli.ReviveCommand, "gemini --resume latest")
	clitest.WantField(t, "fork_command", cli.ForkCommand, "gemini --session-file {session_file}")
	if cli.Conversations == nil {
		t.Error("gemini reads no conversations back, want its own (captures the fork's minted id)")
	}
	clitest.WantField(t, "install", cli.Install, deps.Recipe{NPM: "@google/gemini-cli"})
}
