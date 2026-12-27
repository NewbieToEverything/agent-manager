// Package copilot is everything agent-manager knows about GitHub Copilot CLI.
package copilot

import (
	_ "embed"

	"github.com/YoanWai/agent-manager/internal/catalog"
	"github.com/YoanWai/agent-manager/internal/config"
)

//go:embed cli.toml
var definition string

func CLI() (config.CLI, error) {
	return config.ReadCLI(definition, config.Adapter{
		Screen: screen,
		Models: catalog.ReadACP,
		MCP:    addMCP,
		Report: addPlugin,
	})
}
