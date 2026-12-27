package gemini

import (
	"testing"

	"github.com/YoanWai/agent-manager/internal/catalog"
	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

var fakes = map[string]func() error{"acp-gemini": func() error {
	parts := clitest.Recorded("acp.json")
	return clitest.ServeLines(func(request clitest.Request) any {
		switch request.Method {
		case "initialize":
			return clitest.Result(request, map[string]any{"protocolVersion": 1})
		case "session/new":
			return clitest.Result(request, parts["session_new"])
		}
		return nil
	})
}}

func TestReaderTakesEveryValueFromTheCLI(t *testing.T) {
	cli, err := CLI()
	testenv.Must(t, err)
	clitest.WantModels(t, cli.Models, "acp-gemini", catalog.Catalog{Models: []catalog.Model{
		{ID: "auto", Label: "Auto", Default: true},
		{ID: "gemini-3.1-pro-preview", Label: "gemini-3.1-pro-preview"},
		{ID: "gemini-3.8-flash", Label: "gemini-3.8-flash"},
	}})
}
