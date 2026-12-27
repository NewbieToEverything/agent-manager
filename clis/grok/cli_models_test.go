package grok

import (
	"encoding/json"
	"testing"

	"github.com/YoanWai/agent-manager/internal/catalog"
	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

var fakes = map[string]func() error{"acp-grok": func() error {
	parts := clitest.Recorded("acp.json")
	var sets map[string]json.RawMessage
	if err := json.Unmarshal(parts["set_config_option"], &sets); err != nil {
		return err
	}
	return clitest.ServeLines(func(request clitest.Request) any {
		switch request.Method {
		case "initialize":
			return clitest.Result(request, map[string]any{"protocolVersion": 1, "authMethods": []any{map[string]any{"id": "interactive"}, map[string]any{"id": "cached_token"}}})
		case "authenticate":
			return clitest.Refusal(request, -32602, "authentication must remain unchanged")
		case "session/new":
			return clitest.Result(request, parts["session_new"])
		case "session/set_config_option":
			var params struct {
				Value string `json:"value"`
			}
			_ = json.Unmarshal(request.Params, &params)
			return clitest.Result(request, sets[params.Value])
		}
		return nil
	})
}}

// grok keeps the session's level current even for a model without it.
func TestReaderTakesEveryValueFromTheCLI(t *testing.T) {
	cli, err := CLI()
	testenv.Must(t, err)
	clitest.WantModels(t, cli.Models, "acp-grok", catalog.Catalog{Models: []catalog.Model{
		{ID: "grok-4.7", Label: "Grok 4.7", Efforts: []string{"xhigh", "high", "medium", "low"}, DefaultEffort: "xhigh", Default: true},
		{ID: "grok-4.5", Label: "Grok 4.5", Efforts: []string{"high", "medium", "low"}},
	}})
}
