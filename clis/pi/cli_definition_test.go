package pi

import (
	"regexp"
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/deps"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestPiDefaults(t *testing.T) {
	cli, err := CLI()
	testenv.Must(t, err)
	clitest.WantField(t, "command", cli.Command, "pi")
	clitest.WantField(t, "minimum_version", cli.MinimumVersion, "0.84.3")
	clitest.WantField(t, "prompt_flag", cli.PromptFlag, "")
	clitest.WantField(t, "session_id_flag", cli.SessionIDFlag, "--session-id")
	clitest.WantField(t, "resume_by_id_command", cli.ResumeByIDCommand, "pi --session {id}")
	clitest.WantField(t, "resume_picker_command", cli.ResumePickerCommand, "pi --resume")
	clitest.WantField(t, "resume_picker_keys", cli.ResumePickerKeys, "")
	clitest.WantField(t, "revive_command", cli.ReviveCommand, "pi --continue")
	clitest.WantField(t, "fork_command", cli.ForkCommand, "pi --fork {id} --session-id {new_id}")
	clitest.WantField(t, "input_prefix", cli.InputPrefix, "^")
	clitest.WantField(t, "install", cli.Install, deps.Recipe{
		Unix:       "curl -fsSL https://pi.dev/install.sh | sh",
		WindowsNPM: "--ignore-scripts @earendil-works/pi-coding-agent",
	})
}

func TestPiTakesTheModelAndEffort(t *testing.T) {
	cli, err := CLI()
	testenv.Must(t, err)
	chosen := cli.WithChoice(config.Choice{Model: "openai-codex/gpt-6-sol", Effort: "high"})
	flags := ` --model 'openai-codex/gpt-6-sol' --thinking 'high'`
	clitest.WantField(t, "command", chosen.Command, "pi"+flags)
	clitest.WantField(t, "revive_command", chosen.ReviveCommand, "pi --continue"+flags)
	clitest.WantField(t, "resume_by_id_command", chosen.ResumeByIDCommand, "pi --session {id}"+flags)
	clitest.WantField(t, "resume_picker_command", chosen.ResumePickerCommand, "pi --resume"+flags)
	clitest.WantField(t, "fork_command", chosen.ForkCommand, "pi --fork {id} --session-id {new_id}"+flags)
}

func TestPiActivityCutoffReadsTheSpinnerBorder(t *testing.T) {
	cli, err := CLI()
	testenv.Must(t, err)
	cutoff := regexp.MustCompile(cli.ActivityCutoff)
	for row, want := range map[string]bool{
		"──────────────────────────────────────────────────": true,
		"── ⠧ Working ─────────────────────────────────────": true,
		"── ⠹ Compacting context ─────────────────────────":  true,
		"─── ↑ 2 more ─────────────────────────────────────": false,
		"─── ↓ 1 more ─────────────────────────────────────": false,
		"a draft that trails off ────────────":               false,
		"⠧ Working": false,
	} {
		if got := cutoff.MatchString(row); got != want {
			t.Errorf("activity_cutoff on %q = %v, want %v", row, got, want)
		}
	}
	pane := "output\n── ⠧ Working ──────────\n\n──────────────────\n~\n$0.000"
	if loc := cutoff.FindStringIndex(pane); loc == nil || loc[0] != 0 || pane[loc[1]:] != "\n~\n$0.000" {
		t.Fatalf("whole-pane cutoff = %v on %q, want one match from the origin to the bottom rule", loc, pane)
	}
}
