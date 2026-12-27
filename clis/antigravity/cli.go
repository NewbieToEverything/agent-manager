// Package antigravity is everything agent-manager knows about Antigravity CLI.
package antigravity

import (
	_ "embed"

	"github.com/YoanWai/agent-manager/internal/agentsession"
	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/conversation"
)

//go:embed cli.toml
var definition string

func CLI() (config.CLI, error) {
	return config.ReadCLI(definition, config.Adapter{
		Conversations: agentsession.Listing(conversations),
		Follow:        conversation.Reading(current),
		Models:        readModels,
		MCP:           addMCP,
	})
}
