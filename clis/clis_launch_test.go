package clis

import (
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/launch"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestAssembleResumesEveryAgentCLIByID(t *testing.T) {
	cfg, err := Default()
	testenv.Must(t, err)
	for _, name := range cfg.CLINames() {
		tool := cfg.CLIs[name]
		want := strings.ReplaceAll(tool.ResumeByIDCommand, "{id}", "'conv-1'")
		if !strings.Contains(tool.ResumeByIDCommand, "{id}") {
			t.Fatalf("%s has no resume_by_id_command to resume with: %q", name, tool.ResumeByIDCommand)
		}
		quiet := launch.AssembleResume(tool, "", "conv-1", true, true)
		if quiet.Command != want || quiet.AgentSessionID != "conv-1" || quiet.LaunchPrompt != "" || len(quiet.PendingInputs) != 0 {
			t.Fatalf("%s promptless resume = %+v, want %q and nothing sent", name, quiet, want)
		}
		prompted := launch.AssembleResume(tool, "pick up where we left off", "conv-1", false, true)
		if prompted.Command != want || prompted.LaunchPrompt != "" || len(prompted.PendingInputs) != 1 || !strings.HasSuffix(prompted.PendingInputs[0], "pick up where we left off") {
			t.Fatalf("%s prompted resume = %+v, want the prompt typed in", name, prompted)
		}
	}
}
