// Package claude is everything agent-manager knows about Claude Code.
package claude

import (
	_ "embed"

	"github.com/YoanWai/agent-manager/internal/agentsession"
	"github.com/YoanWai/agent-manager/internal/config"
)

//go:embed cli.toml
var definition string

func CLI() (config.CLI, error) {
	return config.ReadCLI(definition, config.Adapter{
		Screen:      screen,
		Saved:       saved,
		Transcript:  &agentsession.Transcript{Path: launchTranscriptPath, Tail: transcriptTail},
		Models:      readModels,
		MCP:         addMCP,
		StatusHooks: addHooks,
	})
}
