package ui

import (
	"github.com/YoanWai/agent-manager/internal/keybind"
	"github.com/YoanWai/agent-manager/internal/store"
	"github.com/YoanWai/agent-manager/internal/tmux"
	uiframe "github.com/YoanWai/agent-manager/internal/ui/frame"
	uihelp "github.com/YoanWai/agent-manager/internal/ui/help"
	uiquick "github.com/YoanWai/agent-manager/internal/ui/quick"
	uirail "github.com/YoanWai/agent-manager/internal/ui/rail"
	uireview "github.com/YoanWai/agent-manager/internal/ui/review"
	tea "github.com/charmbracelet/bubbletea"
)

// helpHost is the root as the key map reads it.
type helpHost struct{ *Model }

func (h helpHost) KeyTables() uihelp.Tables {
	return uihelp.Tables{Session: h.services.keys, List: h.services.listKeys, ArrowStep: h.prefs.arrowStep, ArrowAttach: h.prefs.arrowAttach,
		AttachedBack: h.prefs.arrowAttach && h.attachBindsPromptHead()}
}

// attachBindsPromptHead asks the host the selected row attaches on. A
// remote row's host is Linux or macOS, whatever this machine runs.
func (h helpHost) attachBindsPromptHead() bool {
	selection, _ := h.rail.Selected()
	return selection.Remote() || tmux.AttachedPromptHead
}

func (h helpHost) Glyphs() uihelp.Glyphs {
	return uihelp.Glyphs{
		Mode:             h.prefs.glyphMode,
		RowMenu:          uirail.MenuGlyph,
		Reorder:          h.glyphs().ReorderGrip,
		AfterTurnArchive: h.afterTurnGlyph(store.AfterTurnArchive),
		AfterTurnKill:    h.afterTurnGlyph(store.AfterTurnKill),
	}
}

func (h helpHost) QuickKeys() uihelp.QuickKeys {
	return uihelp.QuickKeys{Model: uiquick.ModelKey, Effort: uiquick.EffortKey, Profile: uiquick.ProfileKey, Env: uiquick.EnvKey}
}

func (h helpHost) ReviewRows() [][2]string {
	return uireview.HelpRows(h.services.listKeys.Binding(keybind.Help), h.prefs.glyphMode)
}

func (h helpHost) CursorMarker() string { return uiframe.CursorMarker }

func (h helpHost) Context(width int) uihelp.Context { return uihelp.ContextFor(h, width) }

func (h helpHost) Styles() uihelp.Styles { return uihelp.CurrentStyles() }

func (h helpHost) CardChromeRows(width int, hints [][2]string) int {
	return h.cardSizing(hints).ChromeRows(width)
}

func (h helpHost) TakeForeground() { h.takeForeground() }

func (h helpHost) OpenDocs() tea.Cmd { return openLink(docsURL) }

// openHelp scopes the key map to Review when Review is underneath. The base
// is read here, to open, and never again.
func (m *Model) openHelp() {
	scope := uihelp.Global
	if m.base == baseReview {
		scope = uihelp.Review
	}
	m.push(uihelp.NewSurface(helpHost{m}, scope))
}
