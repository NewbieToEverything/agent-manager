package main

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/crashreport"
	"github.com/YoanWai/agent-manager/internal/store"
	tea "github.com/charmbracelet/bubbletea"
)

func crashReportsEnabled() (enabled bool, resultErr error) {
	dir, err := config.Dir()
	if err != nil {
		return false, err
	}
	path := filepath.Join(dir, "state.db")
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	saved, err := store.Open(path)
	if err != nil {
		return false, err
	}
	defer func() { resultErr = errors.Join(resultErr, saved.Close()) }()
	value, err := saved.Setting(crashreport.Setting)
	return value == "on", err
}

type crashModel struct {
	tea.Model
	reporter *crashreport.Reporter
}

func (model crashModel) Init() tea.Cmd {
	defer model.reporter.Repanic()
	return model.command(model.Model.Init())
}

func (model crashModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	defer model.reporter.Repanic()
	next, command := model.Model.Update(msg)
	model.Model = next
	return model, model.command(command)
}

func (model crashModel) View() string {
	defer model.reporter.Repanic()
	return model.Model.View()
}

func (model crashModel) command(command tea.Cmd) tea.Cmd {
	if command == nil {
		return nil
	}
	return func() tea.Msg {
		defer model.reporter.Repanic()
		msg := command()
		if batch, ok := msg.(tea.BatchMsg); ok {
			for index, child := range batch {
				batch[index] = model.command(child)
			}
		}
		return msg
	}
}
