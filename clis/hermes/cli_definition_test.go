package hermes

import (
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/deps"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestHermesDefaults(t *testing.T) {
	cli, err := CLI()
	testenv.Must(t, err)
	clitest.WantField(t, "command", cli.Command, "hermes --cli")
	clitest.WantField(t, "prompt_mode", cli.PromptMode, "send")
	clitest.WantField(t, "session_id_flag", cli.SessionIDFlag, "")
	clitest.WantField(t, "resume_by_id_command", cli.ResumeByIDCommand, "hermes --cli --resume {id}")
	clitest.WantField(t, "resume_picker_command", cli.ResumePickerCommand, "hermes --cli {choice} sessions browse")
	clitest.WantField(t, "resume_picker_keys", cli.ResumePickerKeys, "")
	clitest.WantField(t, "catalog_command", cli.CatalogCommand, "hermes serve --skip-build --port 0 --isolated")
	clitest.WantField(t, "install", cli.Install, deps.Recipe{
		Unix:    "curl -fsSL https://hermes-agent.nousresearch.com/install.sh | bash",
		Windows: "& ([scriptblock]::Create((irm https://hermes-agent.nousresearch.com/install.ps1))) -NonInteractive -Branch main",
	})
}

// Hermes takes the profile, the provider with its model, and the effort, in
// that order; its session browser takes them ahead of the subcommand, and
// the fork line it does not have stays empty.
func TestHermesTakesTheProfileModelAndEffort(t *testing.T) {
	cli, err := CLI()
	testenv.Must(t, err)
	chosen := cli.WithChoice(config.Choice{Provider: "xai-oauth", Model: "grok-4.6", Effort: "high", Profile: "work"})
	flags := ` -p 'work' --provider 'xai-oauth' -m 'grok-4.6' --reasoning 'high'`
	clitest.WantField(t, "command", chosen.Command, "hermes --cli"+flags)
	clitest.WantField(t, "resume_picker_command", chosen.ResumePickerCommand, "hermes --cli"+flags+" sessions browse")
	clitest.WantField(t, "fork_command", chosen.ForkCommand, "")
	clitest.WantField(t, "resume_picker_command with no choice", cli.WithChoice(config.Choice{}).ResumePickerCommand, "hermes --cli sessions browse")
}
