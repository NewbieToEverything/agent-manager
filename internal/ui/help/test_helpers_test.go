package help

import (
	"github.com/YoanWai/agent-manager/internal/keybind"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const testCursorMarker = "<cursor>"

func runeKey(s string) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func namedKey(t tea.KeyType) tea.KeyMsg { return tea.KeyMsg{Type: t} }

func testContext(width int) Context {
	return Context{
		SessionKeys: keybind.DefaultSession(),
		ListKeys:    keybind.DefaultList(),
		ArrowStep:   true,
		Width:       width,
		Glyphs: Glyphs{
			RowMenu:          "[…]",
			Reorder:          "⠿",
			AfterTurnArchive: "↓",
			AfterTurnKill:    "■",
		},
		QuickKeys:    QuickKeys{Model: "ctrl+l", Effort: "ctrl+x", Profile: "ctrl+y", Env: "ctrl+g"},
		CursorMarker: testCursorMarker,
		ReviewRows:   [][2]string{{"c", "comment on the line"}},
		Styles: Styles{
			Section: lipgloss.NewStyle().Bold(true),
			Rule:    lipgloss.NewStyle(),
			Key:     lipgloss.NewStyle().Bold(true),
			Muted:   lipgloss.NewStyle(),
			Subtle:  lipgloss.NewStyle(),
			Value:   lipgloss.NewStyle(),
			Match:   lipgloss.NewStyle().Bold(true),
		},
	}
}
