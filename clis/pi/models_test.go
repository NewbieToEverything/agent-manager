package pi

import (
	"testing"

	"github.com/YoanWai/agent-manager/internal/catalog"
	"github.com/YoanWai/agent-manager/internal/clitest"
)

var fakes = map[string]func() error{"pi": clitest.ServePi}

func TestReaderTakesEveryValueFromTheCLI(t *testing.T) {
	clitest.WantModels(t, ReadModels, "pi", catalog.Catalog{Models: []catalog.Model{
		{ID: "anthropic/claude-haiku-4-5", Label: "Claude Haiku 4.5 (latest)", Efforts: []string{"off", "minimal", "low", "medium", "high"}},
		{ID: "anthropic/claude-opus-5", Label: "Claude Opus 5", Efforts: []string{"minimal", "low", "medium", "high", "xhigh", "max"}, Default: true},
		{ID: "anthropic/claude-sonnet-5", Label: "Claude Sonnet 5", Efforts: []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}},
	}})
}
