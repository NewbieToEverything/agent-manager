package antigravity

import (
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/deps"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestAntigravityDefaults(t *testing.T) {
	cli, err := CLI()
	testenv.Must(t, err)
	clitest.WantField(t, "session_id_flag", cli.SessionIDFlag, "")
	clitest.WantField(t, "resume_by_id_command", cli.ResumeByIDCommand, "agy --conversation {id}")
	// agy -i /resume would hand "/resume" to the model as a prompt.
	clitest.WantField(t, "resume_picker_command", cli.ResumePickerCommand, "agy")
	clitest.WantField(t, "resume_picker_keys", cli.ResumePickerKeys, "/resume")
	clitest.WantField(t, "install", cli.Install, deps.Recipe{
		Unix:    "curl -fsSL https://antigravity.google/cli/install.sh | bash",
		Windows: "irm https://antigravity.google/cli/install.ps1 | iex",
	})
}

func TestAntigravityTakesTheModelAndEffort(t *testing.T) {
	cli, err := CLI()
	testenv.Must(t, err)
	clitest.WantField(t, "catalog_command", cli.CatalogCommand, "agy models")
	clitest.WantField(t, "minimum_version", cli.MinimumVersion, "1.3.4")
	chosen := cli.WithChoice(config.Choice{Model: "gemini-3.8-flash", Effort: "low"})
	flags := ` --model 'gemini-3.8-flash' --effort 'low'`
	clitest.WantField(t, "command", chosen.Command, "agy"+flags)
	clitest.WantField(t, "revive_command", chosen.ReviveCommand, "agy -c"+flags)
	clitest.WantField(t, "resume_by_id_command", chosen.ResumeByIDCommand, "agy --conversation {id}"+flags)
}
