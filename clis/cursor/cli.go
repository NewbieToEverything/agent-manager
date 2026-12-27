// Package cursor is everything agent-manager knows about Cursor CLI.
package cursor

import (
	_ "embed"

	"github.com/YoanWai/agent-manager/internal/agentsession"
	"github.com/YoanWai/agent-manager/internal/catalog"
	"github.com/YoanWai/agent-manager/internal/config"
)

//go:embed cli.toml
var definition string

func CLI() (config.CLI, error) {
	return config.ReadCLI(definition, config.Adapter{
		Conversations: agentsession.Listing(conversations),
		Models:        catalog.ReadACP,
		MCP:           addMCP,
	})
}
