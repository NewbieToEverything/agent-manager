// Package clis is every agent CLI the manager supports, one folder each. A
// folder holds all that is particular to its CLI, so supporting another one
// takes a folder beside these and its line below.
package clis

import (
	"fmt"

	"github.com/YoanWai/agent-manager/clis/antigravity"
	"github.com/YoanWai/agent-manager/clis/claude"
	"github.com/YoanWai/agent-manager/clis/codex"
	commandcode "github.com/YoanWai/agent-manager/clis/command-code"
	"github.com/YoanWai/agent-manager/clis/copilot"
	"github.com/YoanWai/agent-manager/clis/cursor"
	"github.com/YoanWai/agent-manager/clis/gemini"
	"github.com/YoanWai/agent-manager/clis/grok"
	"github.com/YoanWai/agent-manager/clis/hermes"
	"github.com/YoanWai/agent-manager/clis/kiro"
	"github.com/YoanWai/agent-manager/clis/muse"
	"github.com/YoanWai/agent-manager/clis/omp"
	"github.com/YoanWai/agent-manager/clis/opencode"
	"github.com/YoanWai/agent-manager/clis/pi"
	"github.com/YoanWai/agent-manager/internal/config"
)

// folders lists the CLIs in the order the pickers show them.
var folders = []struct {
	name string
	cli  func() (config.CLI, error)
}{
	{"claude", claude.CLI},
	{"opencode", opencode.CLI},
	{"codex", codex.CLI},
	{"grok", grok.CLI},
	{"gemini", gemini.CLI},
	{"pi", pi.CLI},
	{"antigravity", antigravity.CLI},
	{"command-code", commandcode.CLI},
	{"copilot", copilot.CLI},
	{"cursor", cursor.CLI},
	{"hermes", hermes.CLI},
	{"kiro", kiro.CLI},
	{"muse", muse.CLI},
	{"omp", omp.CLI},
}

// Default is the built-in configuration: these CLIs beside the manager's own
// tools. It does not touch the filesystem.
func Default() (config.Config, error) {
	byName := make(map[string]config.CLI, len(folders))
	for i, folder := range folders {
		cli, err := folder.cli()
		if err != nil {
			return config.Config{}, fmt.Errorf("clis/%s/cli.toml: %w", folder.name, err)
		}
		cli.Order = i + 1
		byName[folder.name] = cli
	}
	return config.New(byName)
}
