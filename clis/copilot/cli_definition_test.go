package copilot

import (
	"reflect"
	"testing"

	"github.com/YoanWai/agent-manager/internal/catalog"
	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/deps"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestCopilotDefaults(t *testing.T) {
	cli, err := CLI()
	testenv.Must(t, err)
	clitest.WantField(t, "command", cli.Command, "copilot")
	clitest.WantField(t, "minimum_version", cli.MinimumVersion, "1.0.51")
	clitest.WantField(t, "prompt_flag", cli.PromptFlag, "-i")
	clitest.WantField(t, "session_id_flag", cli.SessionIDFlag, "--session-id")
	clitest.WantField(t, "resume_by_id_command", cli.ResumeByIDCommand, "copilot --resume {id}")
	clitest.WantField(t, "resume_picker_command", cli.ResumePickerCommand, "copilot --resume")
	clitest.WantField(t, "resume_picker_keys", cli.ResumePickerKeys, "")
	clitest.WantField(t, "revive_command", cli.ReviveCommand, "copilot --continue")
	clitest.WantField(t, "fork_command", cli.ForkCommand, "")
	clitest.WantField(t, "fork_keys", cli.ForkKeys, "")
	clitest.WantField(t, "catalog_command", cli.CatalogCommand, "copilot --acp")
	clitest.WantField(t, "model_args", cli.ModelArgs, "--model {model}")
	clitest.WantField(t, "effort_args", cli.EffortArgs, "--reasoning-effort {effort}")
	clitest.WantField(t, "default_status", cli.DefaultStatus, "idle")
	clitest.WantField(t, "turn_end", cli.TurnEnd, "")
	if cli.Conversations != nil || cli.Report == nil || cli.Screen == nil {
		t.Errorf("copilot reads conversations back %v, reports them %v, clears its scrollbar %v", cli.Conversations != nil, cli.Report != nil, cli.Screen != nil)
	}
	if reflect.ValueOf(cli.Models).Pointer() != reflect.ValueOf(catalog.ReadACP).Pointer() {
		t.Error("copilot's models do not come over ACP")
	}
	clitest.WantField(t, "install", cli.Install, deps.Recipe{
		Unix:    "curl -fsSL https://gh.io/copilot-install | bash",
		Windows: "winget install --id GitHub.Copilot -e",
	})
}
