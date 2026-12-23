//go:build !unix

package main

import (
	"context"

	"github.com/YoanWai/agent-manager/internal/ui"
	tea "github.com/charmbracelet/bubbletea"
)

func inputOption(*ui.Model) (tea.ProgramOption, func(context.Context, func(tea.Msg))) {
	return func(*tea.Program) {}, nil
}
