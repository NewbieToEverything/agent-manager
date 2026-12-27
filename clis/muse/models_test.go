package muse

import (
	"encoding/json"
	"regexp"
	"testing"

	"github.com/YoanWai/agent-manager/internal/catalog"
	"github.com/YoanWai/agent-manager/internal/clitest"
)

var fakes = map[string]func() error{"muse": func() error {
	parts := clitest.Recorded("serve.json")
	return clitest.ServeLines(func(request clitest.Request) any {
		switch request.Method {
		case "initialize":
			// Muse refuses a client name outside [a-z0-9_].
			var params struct {
				ClientInfo struct {
					Name string `json:"name"`
				} `json:"clientInfo"`
			}
			_ = json.Unmarshal(request.Params, &params)
			if !regexp.MustCompile(`^[a-z0-9_]+$`).MatchString(params.ClientInfo.Name) {
				return clitest.Refusal(request, -32602, "clientInfo.name must be an identifier matching ^[a-z0-9_]+$")
			}
			return clitest.Result(request, map[string]any{})
		case "model/list":
			return clitest.Result(request, parts["model_list"])
		}
		return nil
	})
}}

func TestReaderTakesEveryValueFromTheCLI(t *testing.T) {
	clitest.WantModels(t, readModels, "muse", catalog.Catalog{Models: []catalog.Model{
		{ID: "muse-spark-1.3", Label: "Muse Spark 1.3", Efforts: []string{"minimal", "low", "medium", "high", "xhigh", "max", "ultra"}},
		{ID: "muse-spark-1.2", Label: "Muse Spark 1.2", Default: true},
	}})
}
