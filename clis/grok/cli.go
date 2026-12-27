// Package grok is everything agent-manager knows about Grok Build.
package grok

import (
	_ "embed"

	"github.com/YoanWai/agent-manager/internal/catalog"
	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/conversation"
)

//go:embed cli.toml
var definition string

func CLI() (config.CLI, error) {
	return config.ReadCLI(definition, config.Adapter{
		Saved:   saved,
		Follow:  conversation.Reading(current),
		Models:  catalog.ReadACP,
		Prepare: prepare,
		MCP:     addMCP,
	})
}
