// Package pi is everything agent-manager knows about Pi.
package pi

import (
	_ "embed"

	"github.com/YoanWai/agent-manager/internal/agentsession"
	"github.com/YoanWai/agent-manager/internal/config"
)

//go:embed cli.toml
var definition string

func CLI() (config.CLI, error) {
	return config.ReadCLI(definition, config.Adapter{
		Saved:      saved,
		Transcript: &agentsession.Transcript{Path: transcriptPath, Tail: transcriptTail},
		Models:     ReadModels,
		Report:     addExtension,
	})
}
