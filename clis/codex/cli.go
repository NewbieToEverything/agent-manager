// Package codex is everything agent-manager knows about Codex.
package codex

import (
	_ "embed"

	"github.com/YoanWai/agent-manager/internal/agentsession"
	"github.com/YoanWai/agent-manager/internal/config"
)

//go:embed cli.toml
var definition string

func CLI() (config.CLI, error) {
	return config.ReadCLI(definition, config.Adapter{
		Conversations: agentsession.Listing(conversations),
		Models:        readModels,
		Prepare:       prepare,
		MCP:           addMCP,
		Report:        addHooks,
	})
}
