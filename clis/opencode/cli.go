// Package opencode is everything agent-manager knows about OpenCode.
package opencode

import (
	_ "embed"

	"github.com/YoanWai/agent-manager/internal/config"
)

//go:embed cli.toml
var definition string

func CLI() (config.CLI, error) {
	return config.ReadCLI(definition, config.Adapter{
		Conversations: store{},
		Saved:         saved,
		Fork:          fork,
		Models:        readModels,
		MCP:           addMCP,
		Report:        addPlugin,
	})
}
