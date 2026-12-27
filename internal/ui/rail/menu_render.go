package rail

import (
	"strings"

	"github.com/YoanWai/agent-manager/internal/keybind"
	"github.com/YoanWai/agent-manager/internal/ui/presentation"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

const (
	menuMinWidth = 24
	menuMaxWidth = 40
	menuChrome   = 4
	menuKeyGap   = 3
)

func (r *renderer) prepareMenu() {
	if !r.model.menu.active {
		return
	}
	items, index := len(r.model.menu.items), r.model.menu.index
	shown := min(items, max(r.ctx.TerminalHeight-2, 1))
	first := min(max(r.previous.MenuFirst, index-shown+1, 0), index, items-shown)
	menu := r.renderMenu(first, shown)
	width := 0
	for _, line := range menu {
		width = max(width, ansi.StringWidth(line))
	}
	anchorX, anchorY := r.model.menu.anchorX, r.model.menu.anchorY
	if r.model.menu.atRow {
		anchorX, anchorY = r.rowAnchor()
	}
	left := anchorX + 1
	if left+width > r.ctx.TerminalWidth {
		left = max(anchorX-width, 0)
	}
	top := anchorY
	if top+len(menu) > r.ctx.TerminalHeight {
		top = max(r.ctx.TerminalHeight-len(menu), 0)
	}
	r.frame.Menu = menu
	r.frame.MenuRect = Rect{Left: left, Top: top, Width: width, Height: len(menu)}
	r.frame.MenuFirst = first
}

// rowAnchor is where the menu's row ends on screen, the spot a click on its
// […] would have opened it from.
func (r *renderer) rowAnchor() (int, int) {
	for y, line := range r.frame.Lines {
		if line.HitOK && line.Hit.key() == r.model.menu.key {
			return r.ctx.Width - menuButtonWidth, r.ctx.BodyOriginY + y
		}
	}
	return r.ctx.Width - menuButtonWidth, r.ctx.BodyOriginY
}

func (r renderer) renderMenu(first, shown int) []string {
	glyphs := make([]string, len(r.model.menu.items))
	need := menuMinWidth
	for i, item := range r.model.menu.items {
		glyphs[i] = r.menuGlyph(item)
		need = max(need, ansi.StringWidth(item.label)+ansi.StringWidth(glyphs[i])+menuChrome+menuKeyGap)
	}
	width := min(need, menuMaxWidth, max(r.ctx.TerminalWidth, menuMinWidth))
	inner := width - menuChrome
	border := lipgloss.NewStyle().Foreground(colorOf(r.ctx.Theme.Border))
	edge := border.Render("│")
	background := mix(r.ctx.Theme.Bg, r.ctx.Theme.Surface, 0.35)
	// A clipped menu names the side that holds more entries on its border.
	above, below := "", ""
	if first > 0 {
		above = "  " + r.glyphs().UpdateGlyph + " more"
	}
	if first+shown < len(r.model.menu.items) {
		below = "─ " + r.glyphs().DownloadGlyph + " more "
	}
	title := ansi.Truncate(r.model.menu.title, max(width-8-ansi.StringWidth(above), 1), "…") + above
	rows := []string{paint(cardTitleRow(width, title, border, r.ctx.GlyphMode), width, background)}
	for i := first; i < first+shown; i++ {
		item := r.model.menu.items[i]
		if item.label == "" {
			rows = append(rows, paint(border.Render("├"+strings.Repeat("─", width-2)+"┤"), width, background))
			continue
		}
		glyph := glyphs[i]
		gap := strings.Repeat(" ", max(inner-ansi.StringWidth(item.label)-ansi.StringWidth(glyph), 1))
		var line string
		if i == r.model.menu.index {
			ink := lipgloss.NewStyle().Foreground(colorOf(r.ctx.Theme.Bg)).Background(colorOf(r.ctx.Theme.Accent)).Bold(true)
			if item.danger {
				ink = ink.Background(colorOf(r.ctx.Theme.Errored))
			}
			line = ink.Render(" " + item.label + gap + glyph + " ")
		} else {
			ink := lipgloss.NewStyle().Foreground(colorOf(r.ctx.Theme.Text))
			if item.danger {
				ink = ink.Foreground(colorOf(r.ctx.Theme.Errored))
			}
			line = " " + ink.Render(item.label) + gap + r.palette.subtle.Render(glyph) + " "
		}
		rows = append(rows, paint(edge+line+edge, width, background))
	}
	return append(rows, paint(border.Render(r.chrome().BottomLeftGlyph+below+strings.Repeat("─", width-2-ansi.StringWidth(below))+r.chrome().BottomRightGlyph), width, background))
}

func cardTitleRow(width int, title string, border lipgloss.Style, mode presentation.GlyphMode) string {
	g := presentation.ChromeFor(mode)
	left := g.TopLeftGlyph + "─ "
	right := " " + strings.Repeat("─", max(width-ansi.StringWidth(left)-ansi.StringWidth(title)-2, 0)) + g.TopRightGlyph
	return border.Render(left) + title + border.Render(right)
}

func (r renderer) menuGlyph(item menuItem) string {
	if item.key != "" {
		return item.key
	}
	binding := ""
	switch item.action {
	case Attach:
		binding = keybind.Attach
	case NewSession:
		binding = keybind.NewSession
	case NewGroup:
		binding = keybind.NewGroup
	case NewConnection:
		binding = keybind.NewConnection
	case Fork:
		binding = keybind.Fork
	case Revive:
		binding = keybind.Revive
	case Restart:
		binding = keybind.Restart
	case Kill:
		binding = keybind.Kill
	case Archive:
		binding = keybind.Archive
	case Restore:
		binding = keybind.Restore
	case Delete:
		binding = keybind.Delete
	case Prompt:
		binding = keybind.Prompt
	case CopyMenu:
		binding = keybind.CopyReply
	case NewTerminal:
		binding = keybind.Terminal
	case OpenEditor:
		binding = keybind.Editor
	case RenameAction:
		binding = keybind.Rename
	case MoveToGroup:
		binding = keybind.Move
	case OpenReview:
		binding = keybind.Review
	case OpenSettings:
		binding = keybind.Settings
	case CancelEnd:
		binding = keybind.CancelEnd
	case MoveUp:
		binding = keybind.ReorderUp
	case MoveDown:
		binding = keybind.ReorderDown
	case MarkIdle:
		binding = keybind.MarkIdle
	}
	if binding == "" {
		return ""
	}
	return presentation.KeyLabel(r.ctx.GlyphMode, r.ctx.ListKeys.Binding(binding).Text("/", r.ctx.GlyphMode.Effective() != presentation.GlyphModeBasic))
}
