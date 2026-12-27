package frame

import (
	"strings"

	"github.com/YoanWai/agent-manager/internal/ui/presentation"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

const (
	CardPaddingX = 3
	CardChromeX  = 2
	// These place a card's body inside it: under the title edge and the blank
	// row after it, past the left edge and the padding.
	CardBodyRow    = 2
	CardBodyColumn = 1 + CardPaddingX
)

type Fill func(s string, width int, bg string) string

func CardWidthFor(cols int) int {
	width := 64
	if cols >= 28 && width > cols-4 {
		width = cols - 4
	}
	return width
}

func CardInnerWidth(width int) int { return width - CardChromeX - 2*CardPaddingX }

// ChromeRows is the rows a card spends around its body: the title edge and
// the blank under it, the blank above the hint, the hint's rule and its
// hintRows rows, and the bottom edge; a status adds its statusRows and the
// blank above them.
func ChromeRows(hintRows, statusRows int) int {
	rows := 5 + hintRows
	if statusRows > 0 {
		rows += 1 + statusRows
	}
	return rows
}

// Context is the terminal a card floats over. Status is the status line the
// frame would show if it had one.
type Context struct {
	Width  int
	Height int
	Status string
}

// Chrome is what painting a card needs from the live theme: its edge tone,
// the accent its title reads in, the block fill inside it, and the caps on
// its foot.
type Chrome struct {
	Border lipgloss.Style
	Title  lipgloss.Style
	Block  string
	Cap    Cap
	Mode   presentation.GlyphMode
}

// Box is a card's own lines, before the backdrop surrounds them, and the keys
// its foot paints, from the card's own first row and column.
func Box(ctx Context, chrome Chrome, width int, title, body string, hint [][2]string, fill Fill) ([]string, KeyHits) {
	inner := CardInnerWidth(width)
	pad := strings.Repeat(" ", CardPaddingX)
	edge := chrome.Border.Render("│")

	row := func(line string) string {
		return fill(edge+pad+presentation.PadRight(line, inner)+pad+edge, width, chrome.Block)
	}
	rule := func(left, right string) string {
		return fill(chrome.Border.Render(left+strings.Repeat("─", width-2)+right), width, chrome.Block)
	}

	lines := []string{titleRow(width, title, chrome, fill), row("")}
	if body != "" {
		for _, line := range strings.Split(body, "\n") {
			lines = append(lines, row(line))
		}
	}
	var foot []string
	if body != "" {
		foot = append(foot, row(""))
	}
	var hits KeyHits
	if len(hint) > 0 {
		foot = append(foot, rule("├", "┤"))
		keys := PaintInline(hint, inner, chrome.Cap)
		hits = keys.Hits.Moved(CardBodyColumn, len(foot))
		for _, line := range strings.Split(keys.Text, "\n") {
			foot = append(foot, row(line))
		}
	}
	g := presentation.ChromeFor(chrome.Mode)
	foot = append(foot, rule(g.BottomLeftGlyph, g.BottomRightGlyph))
	if ctx.Status != "" {
		lines = append(lines, row(""))
		// The status gives way before the foot does on a short terminal.
		for _, line := range presentation.WrapStatus(ctx.Status, inner, ctx.Height-len(lines)-len(foot)) {
			lines = append(lines, row(line))
		}
	}
	return append(lines, foot...), hits.Moved(0, len(lines))
}

// titleRow sets the title into the top edge, so the frame names the dialog
// instead of spending a content row on it.
func titleRow(width int, title string, chrome Chrome, fill Fill) string {
	label := " " + chrome.Title.Render(title) + " "
	dashes := width - 4 - lipgloss.Width(label)
	if dashes < 0 {
		dashes = 0
	}
	g := presentation.ChromeFor(chrome.Mode)
	head := chrome.Border.Render(g.TopLeftGlyph+"──") + label + chrome.Border.Render(strings.Repeat("─", dashes)+g.TopRightGlyph)
	return fill(head, width, chrome.Block)
}

// Placement is where the frame centers a box: its first row, and the columns
// it spans.
func Placement(ctx Context, box []string) (top, left, right int) {
	width := MaxLineWidth(box)
	height := max(ctx.Height, len(box))
	left = max((ctx.Width-width)/2, 0)
	top = max((height-len(box))/2, 0)
	return top, left, left + width
}

func MaxLineWidth(lines []string) int {
	width := 0
	for _, line := range lines {
		if w := ansi.StringWidth(line); w > width {
			width = w
		}
	}
	return width
}
