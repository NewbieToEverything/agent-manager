package cursor

import (
	"encoding/json"
	"testing"

	"github.com/YoanWai/agent-manager/internal/catalog"
	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

var fakes = map[string]func() error{"acp-cursor": func() error {
	authenticated := false
	return clitest.ServeLines(func(request clitest.Request) any {
		switch request.Method {
		case "initialize":
			return clitest.Result(request, map[string]any{
				"protocolVersion": 1,
				"authMethods":     []any{map[string]any{"id": "cursor_login"}},
			})
		case "authenticate":
			var params struct {
				MethodID string `json:"methodId"`
			}
			_ = json.Unmarshal(request.Params, &params)
			if params.MethodID != "cursor_login" {
				return clitest.Refusal(request, -32602, "unknown method")
			}
			authenticated = true
			return clitest.Result(request, map[string]any{})
		case "session/new":
			if !authenticated {
				return clitest.Refusal(request, -32000, "Authentication required")
			}
			return clitest.Result(request, map[string]any{
				"sessionId": "cursor-session",
				"configOptions": []any{map[string]any{
					"id": "model", "category": "model", "currentValue": "default[]",
					"options": []any{
						map[string]any{"value": "default[]", "name": "Auto"},
						map[string]any{"value": "grok-4.7[context=256k,reasoning_effort=high,fast=true]", "name": "Grok 4.7"},
					},
				}},
			})
		}
		return nil
	})
}}

func TestReaderTakesEveryValueFromTheCLI(t *testing.T) {
	cli, err := CLI()
	testenv.Must(t, err)
	clitest.WantModels(t, cli.Models, "acp-cursor", catalog.Catalog{Models: []catalog.Model{
		{ID: "default[]", Label: "Auto", Default: true},
		{ID: "grok-4.7[context=256k,reasoning_effort=high,fast=true]", Label: "Grok 4.7"},
	}})
}
