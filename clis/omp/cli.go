// Package omp is everything agent-manager knows about Oh My Pi.
package omp

import (
	_ "embed"

	"github.com/YoanWai/agent-manager/clis/pi"
	"github.com/YoanWai/agent-manager/internal/agentsession"
	"github.com/YoanWai/agent-manager/internal/config"
)

//go:embed cli.toml
var definition string

func CLI() (config.CLI, error) {
	return config.ReadCLI(definition, config.Adapter{
		Conversations: store{conversations},
		Transcript:    &agentsession.Transcript{Path: transcriptPath, Tail: transcriptTail},
		Models:        pi.ReadModels,
		Report:        addExtension,
	})
}
