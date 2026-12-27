// Package kiro is everything agent-manager knows about Kiro CLI.
package kiro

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
		MCP:           addMCP,
	})
}
