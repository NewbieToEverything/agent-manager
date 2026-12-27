//go:build unix

package main

import (
	"context"
	"os"
	"runtime"

	"github.com/YoanWai/agent-manager/internal/inputguard"
	"github.com/YoanWai/agent-manager/internal/ui"
	"github.com/YoanWai/agent-manager/internal/ui/terminal"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/term"
)

func init() { terminal.ResetInput = inputguard.ResetActive }

// inputOption hands the TUI whole escape sequences when stdin is a terminal,
// so a short read cannot split a mouse report into keys and text. Input that
// is not a terminal keeps Bubble Tea's own reader.
func inputOption(model *ui.Model) (tea.ProgramOption, func(context.Context, func(tea.Msg))) {
	// On systems that formerly cleared pane-colours after a failed sample,
	// keep that fallback even when there is no suitable input/output pair.
	if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
		ui.SetHostPalette(make([]string, 16))
	}
	if !term.IsTerminal(os.Stdin.Fd()) {
		return func(*tea.Program) {}, nil
	}
	guard := inputguard.New(os.Stdin)
	if sameTTY(os.Stdin, os.Stdout) {
		model.EnableStartupColorSampling(guard, os.Stdout)
		return tea.WithInput(guard), func(ctx context.Context, send func(tea.Msg)) {
			for {
				select {
				case <-ctx.Done():
					return
				case reply := <-guard.Replies():
					send(ui.ColorReplyMsg{ColorReply: reply})
				}
			}
		}
	}
	return tea.WithInput(guard), nil
}

func sameTTY(in, out *os.File) bool {
	if !term.IsTerminal(in.Fd()) || !term.IsTerminal(out.Fd()) {
		return false
	}
	a, err := in.Stat()
	if err != nil {
		return false
	}
	b, err := out.Stat()
	return err == nil && os.SameFile(a, b)
}
