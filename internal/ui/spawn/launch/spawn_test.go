package launch

import (
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/sessioncmd"
)

// An empty command opens a shell, so a name no registry holds must stop here.
func TestRunRefusesANameInNeitherRegistry(t *testing.T) {
	t.Parallel()
	services := Services{Lifecycle: &sessioncmd.Lifecycle{}, Config: config.Config{CLIs: map[string]config.CLI{"claude": {}}}}
	result, err := Run(services, Request{Kind: Form, ToolName: "removed", Dir: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "removed is no longer configured") {
		t.Fatalf("Run = %+v, %v; want the unknown name refused", result, err)
	}
}
