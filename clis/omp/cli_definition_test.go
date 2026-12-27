package omp

import (
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/deps"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestOmpDefaults(t *testing.T) {
	cli, err := CLI()
	testenv.Must(t, err)
	clitest.WantField(t, "command", cli.Command, "omp")
	clitest.WantField(t, "resume_by_id_command", cli.ResumeByIDCommand, "omp --resume {id}")
	clitest.WantField(t, "resume_picker_command", cli.ResumePickerCommand, "omp --resume")
	clitest.WantField(t, "resume_picker_keys", cli.ResumePickerKeys, "")
	clitest.WantField(t, "revive_command", cli.ReviveCommand, "omp --continue")
	// omp has no flag that picks the session id or forks from the command
	// line, and takes its startup prompt as a positional argument.
	clitest.WantField(t, "session_id_flag", cli.SessionIDFlag, "")
	clitest.WantField(t, "fork_command", cli.ForkCommand, "")
	clitest.WantField(t, "fork_keys", cli.ForkKeys, "")
	clitest.WantField(t, "prompt_flag", cli.PromptFlag, "")
	clitest.WantField(t, "default_status", cli.DefaultStatus, "finished")
	if cli.InputPrefix == "" {
		t.Error("input_prefix is empty")
	}
	clitest.WantField(t, "install", cli.Install, deps.Recipe{
		Unix:    "curl -fsSL https://omp.sh/install | sh",
		Windows: "irm https://omp.sh/install.ps1 | iex",
	})
}
