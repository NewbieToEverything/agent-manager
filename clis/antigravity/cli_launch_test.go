package antigravity

import (
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/launch"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestAntigravityLaunchAndRevive(t *testing.T) {
	tool, err := CLI()
	testenv.Must(t, err)
	plan := launch.Assemble(tool, "fix the bug", false, true)
	// agy carries the MCP tools, whose descriptions stand in for the note.
	if !strings.HasPrefix(plan.Command, "agy -i '") || !strings.Contains(plan.Command, "fix the bug") || strings.Contains(plan.Command, launch.ProactiveCoordinationNote) {
		t.Fatalf("launch = %+v", plan)
	}
	if plan.AgentSessionID != "" || len(plan.PendingInputs) != 0 {
		t.Fatalf("unexpected session flag or deferred prompt: %+v", plan)
	}
	if got := launch.ReviveCommand(tool, "0ab14c4d-1cb2-454a-b992-b622e29c0825"); got != "agy --conversation '0ab14c4d-1cb2-454a-b992-b622e29c0825'" {
		t.Fatal(got)
	}
	if got := launch.ReviveCommand(tool, ""); got != "agy" {
		t.Fatal(got)
	}
}
