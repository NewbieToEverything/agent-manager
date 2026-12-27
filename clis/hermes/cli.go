// Package hermes is everything agent-manager knows about Hermes Agent.
package hermes

import (
	_ "embed"

	"github.com/YoanWai/agent-manager/internal/config"
)

//go:embed cli.toml
var definition string

func CLI() (config.CLI, error) {
	return config.ReadCLI(definition, config.Adapter{
		Conversations: store{},
		Closing:       closing,
		Models:        readModels,
		MCP:           addMCP,
	})
}
