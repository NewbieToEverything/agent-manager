package kiro

import (
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/deps"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestKiroDefaults(t *testing.T) {
	cli, err := CLI()
	testenv.Must(t, err)
	clitest.WantField(t, "command", cli.Command, "kiro-cli chat")
	clitest.WantField(t, "minimum_version", cli.MinimumVersion, "3.1.0")
	clitest.WantField(t, "prompt_flag", cli.PromptFlag, "")
	clitest.WantField(t, "session_id_flag", cli.SessionIDFlag, "")
	clitest.WantField(t, "resume_by_id_command", cli.ResumeByIDCommand, "kiro-cli chat --resume-id {id}")
	clitest.WantField(t, "resume_picker_command", cli.ResumePickerCommand, "kiro-cli chat --resume-picker")
	clitest.WantField(t, "resume_picker_keys", cli.ResumePickerKeys, "")
	clitest.WantField(t, "revive_command", cli.ReviveCommand, "kiro-cli chat --resume")
	clitest.WantField(t, "fork_command", cli.ForkCommand, "")
	clitest.WantField(t, "fork_keys", cli.ForkKeys, "")
	clitest.WantField(t, "catalog_command", cli.CatalogCommand, "")
	clitest.WantField(t, "default_status", cli.DefaultStatus, "idle")
	clitest.WantField(t, "turn_end", cli.TurnEnd, "")
	clitest.WantField(t, "install", cli.Install, deps.Recipe{
		Unix:    "curl -fsSL https://cli.kiro.dev/install | bash",
		Windows: "irm 'https://cli.kiro.dev/install.ps1' | iex",
	})
}
