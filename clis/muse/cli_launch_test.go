package muse

import (
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/launch"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestMuseLaunchAndRevive(t *testing.T) {
	tool, err := CLI()
	testenv.Must(t, err)
	plan := launch.Assemble(tool, "fix the bug", false, true)
	// Muse carries the MCP tools, whose descriptions stand in for the note.
	if !strings.HasPrefix(plan.Command, "muse '") || strings.Contains(plan.Command, launch.ProactiveCoordinationNote) || !strings.Contains(plan.Command, "fix the bug") {
		t.Fatalf("launch = %+v", plan)
	}
	if plan.AgentSessionID != "" || len(plan.PendingInputs) != 0 {
		t.Fatalf("unexpected session flag or deferred prompt: %+v", plan)
	}
	if got := launch.ReviveCommand(tool, "session-id"); got != "muse resume 'session-id'" {
		t.Fatal(got)
	}
	if got := launch.ReviveCommand(tool, ""); got != "muse resume" {
		t.Fatal(got)
	}
}
