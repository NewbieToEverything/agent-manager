// Package gemini is everything agent-manager knows about Gemini CLI.
package gemini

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
		SessionFile:   sessionFile,
		Follow:        followTelemetry,
		Models:        catalog.ReadACP,
		MCP:           addMCP,
		Report:        logTelemetry,
	})
}
