package omp

import (
	"testing"

	"github.com/YoanWai/agent-manager/internal/catalog"
	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

var fakes = map[string]func() error{"omp": clitest.ServePi}

func TestReaderTakesEveryValueFromTheCLI(t *testing.T) {
	cli, err := CLI()
	testenv.Must(t, err)
	clitest.WantModels(t, cli.Models, "omp", catalog.Catalog{Models: []catalog.Model{
		{ID: "huggingface/deepseek-ai/DeepSeek-R1", Label: "DeepSeek-R1", Efforts: []string{"off", "high", "max"}, Default: true},
		{ID: "huggingface/deepseek-ai/DeepSeek-V3", Label: "DeepSeek-V3", Efforts: []string{"off"}},
		{ID: "huggingface/moonshotai/Kimi-K3", Label: "Kimi K3", Efforts: []string{"off", "low", "high", "max"}},
	}})
}
