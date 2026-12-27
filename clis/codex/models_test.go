package codex

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/catalog"
	"github.com/YoanWai/agent-manager/internal/clitest"
)

var fakes = map[string]func() error{
	"codex": serveModels,
	"exit":  func() error { os.Exit(3); return nil },
}

func serveModels() error {
	var models []map[string]any
	if err := json.Unmarshal(clitest.Recorded("model_list.json")["data"], &models); err != nil {
		return err
	}
	hidden := map[string]any{"model": "hidden-one", "displayName": "Hidden", "hidden": true, "isDefault": false, "defaultReasoningEffort": "low", "supportedReasoningEfforts": []any{}}
	refused := false
	return clitest.ServeLines(func(request clitest.Request) any {
		switch request.Method {
		case "initialize":
			return clitest.Result(request, map[string]any{"userAgent": "fake"})
		case "model/list":
			var params struct {
				Cursor string `json:"cursor"`
			}
			_ = json.Unmarshal(request.Params, &params)
			if params.Cursor == "" {
				// A request of the server's own must be refused before
				// the answer arrives.
				clitest.WriteLine(map[string]any{"jsonrpc": "2.0", "id": "srv-1", "method": "item/tool/requestUserInput", "params": map[string]any{}})
				clitest.WriteLine(map[string]any{"jsonrpc": "2.0", "method": "remoteControl/status/changed", "params": map[string]any{}})
				return clitest.Result(request, map[string]any{"data": models[:1], "nextCursor": "2"})
			}
			if !refused {
				return clitest.Result(request, map[string]any{"data": []any{}, "nextCursor": nil})
			}
			return clitest.Result(request, map[string]any{"data": append(models[1:], hidden), "nextCursor": nil})
		case "":
			refused = string(request.ID) == `"srv-1"` && request.Error != nil
		}
		return nil
	})
}

// The model the server asked about in the middle of the listing is
// refused, the hidden one left out, and the second page followed.
func TestReaderTakesEveryValueFromTheCLI(t *testing.T) {
	levels := []string{"low", "medium", "high", "xhigh", "max", "ultra"}
	clitest.WantModels(t, readModels, "codex", catalog.Catalog{Models: []catalog.Model{
		{ID: "gpt-6.1-sol", Label: "GPT-6.1-Sol", Efforts: levels, DefaultEffort: "low", Default: true},
		{ID: "gpt-6-astra", Label: "GPT-6-Astra", Efforts: levels, DefaultEffort: "low"},
		{ID: "gpt-6-sol", Label: "GPT-6-Sol", Efforts: levels, DefaultEffort: "medium"},
	}})
}

func TestAReaderThatFailsSaysWhy(t *testing.T) {
	if _, err := clitest.Models(t, readModels, "exit"); err == nil || !strings.Contains(err.Error(), "exited before answering") {
		t.Fatalf("exit err = %v", err)
	}
}
