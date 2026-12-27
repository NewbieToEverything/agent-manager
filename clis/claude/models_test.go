package claude

import (
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/catalog"
	"github.com/YoanWai/agent-manager/internal/clitest"
)

var fakes = map[string]func() error{
	"claude": func() error {
		parts := clitest.Recorded("initialize.json")
		return clitest.ServeLines(func(clitest.Request) any {
			clitest.WriteLine(map[string]any{"type": "system", "subtype": "commands_changed"})
			return parts
		})
	},
	"claude-refuses": func() error {
		return clitest.ServeLines(func(clitest.Request) any {
			return map[string]any{"type": "control_response", "response": map[string]any{"subtype": "error", "request_id": "catalog", "error": "Not logged in"}}
		})
	},
}

func TestReaderTakesEveryValueFromTheCLI(t *testing.T) {
	levels := []string{"low", "medium", "high", "xhigh", "max"}
	clitest.WantModels(t, readModels, "claude", catalog.Catalog{Models: []catalog.Model{
		{ID: "default", Label: "Default (recommended)", Efforts: levels, Default: true},
		{ID: "opus", Label: "Opus 5.5", Efforts: levels},
		{ID: "claude-fable-5-1", Label: "Fable 5.1", Efforts: levels},
		{ID: "sonnet", Label: "Sonnet 5.5", Efforts: levels},
		{ID: "haiku", Label: "Haiku 4.5"},
	}})
}

func TestAReaderThatFailsSaysWhy(t *testing.T) {
	if _, err := clitest.Models(t, readModels, "claude-refuses"); err == nil || !strings.Contains(err.Error(), "Not logged in") {
		t.Fatalf("refusal err = %v", err)
	}
}
