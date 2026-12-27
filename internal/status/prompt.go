package status

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/cellbuf"
)

func HasTextBeforeCaret(engine *Engine, tool, row string, caretX int) bool {
	prefix, ok := engine.InputPrefix(tool, row)
	if !ok {
		return false
	}
	return textBetween(row, ansi.StringWidth(prefix), caretX)
}

// ComposerHoldsDraft reports whether the composer under the caret holds a
// draft, wherever the caret sits in it. Text on the composer's marker row
// is a draft unless it is the hint a tool draws into an empty composer:
// wording input_placeholder matches, or text in a faint, italic or
// bright-black pen, which no tool draws typed text in. A pane that shows
// no composer marker row at or above the caret holds no draft, even when
// the tool draws typed text there without its marker, so a message goes
// in. A caret below the captured rows, which a pane and a caret read in
// two calls allow, sits on rows the capture left blank. styled is the pane
// as captured, escapes included.
func ComposerHoldsDraft(engine *Engine, tool, styled string, caretY int) bool {
	pane := newComposerPane(engine, tool, styled)
	_, drafted := pane.composer(caretY)
	return drafted
}

// WithoutComposerHint is a captured pane as plain text, less the hint its
// tool draws into an empty composer: without its pen the hint reads as a
// draft. Text that may be anything else stays.
func WithoutComposerHint(engine *Engine, tool, styled string, caretY int) string {
	plain := ansi.Strip(styled)
	pane := newComposerPane(engine, tool, styled)
	y := pane.hintRow(caretY)
	if y < 0 {
		return plain
	}
	start, row := pane.composerText(y)
	rows := strings.Split(plain, "\n")
	line := []rune(rows[y])
	from, to := RuneAtColumn(line, start), len([]rune(row))
	if from >= to {
		return plain
	}
	blank := strings.Repeat(" ", ansi.StringWidth(string(line[from:to])))
	rows[y] = strings.TrimRight(string(line[:from])+blank+string(line[to:]), " ")
	return strings.Join(rows, "\n")
}

func newComposerPane(engine *Engine, tool, styled string) composerPane {
	return composerPane{engine: engine, tool: tool, styled: styled, rows: strings.Split(engine.Plain(tool, styled), "\n")}
}

// hintRow is the row that can only hold the composer's hint, or nothing,
// and -1 when there is none.
func (p *composerPane) hintRow(caretY int) int {
	y, drafted := p.composer(caretY)
	if y < 0 {
		return -1
	}
	if y == caretY {
		if drafted {
			return -1
		}
		return y
	}
	tr := p.engine.tools[p.tool]
	// opencode draws its marker on the rows under the hint too, so with no
	// caret on the hint only its wording finds it.
	for above := y - 1; above >= 0 && tr.placeholder != nil; above-- {
		if _, ok := p.engine.InputPrefix(p.tool, p.rows[above]); !ok {
			break
		}
		if tr.placeholder.MatchString(p.text(above)) {
			return above
		}
	}
	if drafted {
		return -1
	}
	// A sent prompt can carry the composer's marker. Only the composer has
	// its border right under it.
	if tr.userEcho != nil && tr.userEcho.MatchString(p.rows[y]) {
		if y+1 >= len(p.rows) || strings.TrimSpace(p.rows[y+1]) == "" || tr.chromeLine == nil || !tr.chromeLine.MatchString(p.rows[y+1]) {
			return -1
		}
	}
	return y
}

// composer finds the marker row of the composer under the caret, -1 when
// the pane shows none, and reports whether that composer holds a draft.
func (p *composerPane) composer(caretY int) (int, bool) {
	engine, tool, rows := p.engine, p.tool, p.rows
	tr, ok := engine.tools[tool]
	if !ok || caretY < 0 {
		return -1, false
	}
	for caretY >= len(rows) {
		rows = append(rows, "")
	}
	// cursor and command-code park the caret below their footer. A caret
	// on a blank row with nothing but blank rows up to a marker row is
	// under a line the tool took and has yet to answer.
	parked, footer := blankRows(rows[caretY:]), false
	drafted := false
	for y := caretY; y >= 0; y-- {
		row := rows[y]
		if _, ok := engine.InputPrefix(tool, row); ok {
			if parked && !footer {
				return -1, false
			}
			return y, drafted || p.holdsDraft(y) || (y == caretY && p.continuesADraft(y))
		}
		if strings.TrimSpace(row) == "" {
			continue
		}
		if parked {
			footer = true
			continue
		}
		if engine.MatchesActivityCutoff(tool, row) || (tr.chromeLine != nil && tr.chromeLine.MatchString(strings.TrimRight(row, " \t"))) {
			return -1, false
		}
		drafted = drafted || p.holdsDraft(y)
	}
	return -1, false
}

// composerPane is one captured pane, read for its composer.
type composerPane struct {
	engine *Engine
	tool   string
	styled string
	rows   []string
	// pens is the styled pane as cells, drawn on the first row whose pens
	// have to be read.
	pens *cellbuf.Buffer
}

// composerText is row y up to where its text ends, and the column the text
// starts at, past the prompt marker when the row has one.
func (p *composerPane) composerText(y int) (int, string) {
	prefix, _ := p.engine.InputPrefix(p.tool, p.rows[y])
	row := strings.TrimRightFunc(p.rows[y], unicode.IsSpace)
	// grok closes its composer row with the side of the box around it.
	if boxed := strings.TrimSuffix(row, "│"); boxed != row && strings.TrimRightFunc(boxed, unicode.IsSpace) != boxed {
		row = boxed
	}
	return ansi.StringWidth(prefix), row
}

// text is what row y holds past its prompt marker.
func (p *composerPane) text(y int) string {
	start, row := p.composerText(y)
	line := []rune(row)
	return strings.TrimSpace(string(line[RuneAtColumn(line, start):]))
}

// holdsDraft reports text on row y, past its prompt marker when it has one,
// that is not the tool's hint.
func (p *composerPane) holdsDraft(y int) bool {
	start, row := p.composerText(y)
	text := p.text(y)
	if text == "" {
		return false
	}
	if placeholder := p.engine.tools[p.tool].placeholder; placeholder != nil && placeholder.MatchString(text) {
		return false
	}
	return !p.mutedBetween(y, start, ansi.StringWidth(row))
}

// continuesADraft reports a draft that runs onto marker row y from the row
// above, for a composer that draws its marker on every row: a blank last
// line of that draft reads as an empty composer on its own. The row that
// bounds the composer (pi's rule) is not draft text.
func (p *composerPane) continuesADraft(y int) bool {
	if y == 0 {
		return false
	}
	above := p.rows[y-1]
	if _, ok := p.engine.InputPrefix(p.tool, above); !ok || p.engine.MatchesActivityCutoff(p.tool, above) {
		return false
	}
	return p.holdsDraft(y - 1)
}

// mutedBetween reports whether every visible cell of row y from column
// start up to end is drawn faint, italic or bright black. A reverse-video
// cell is the caret a tool paints itself, on the first cell of a hint as
// of a draft, so it tells nothing and the cells after it decide.
func (p *composerPane) mutedBetween(y, start, end int) bool {
	if p.pens == nil {
		// tmux writes a pen only where it changes, across rows too, so
		// the rows above are what set the pen this row starts in.
		lines := strings.Split(p.styled, "\n")
		width := 0
		for _, line := range lines {
			width = max(width, ansi.StringWidth(line))
		}
		p.pens = cellbuf.NewBuffer(width, len(lines))
		cellbuf.SetContent(p.pens, p.styled)
	}
	muted := false
	for x := start; x < end; x++ {
		cell := p.pens.Cell(x, y)
		// A wide rune's second cell carries no rune of its own.
		if cell.Rune == 0 || unicode.IsSpace(cell.Rune) || cell.Style.Attrs&cellbuf.ReverseAttr != 0 {
			continue
		}
		if cell.Style.Attrs&(cellbuf.FaintAttr|cellbuf.ItalicAttr) == 0 && cell.Style.Fg != ansi.BrightBlack && cell.Style.Fg != ansi.IndexedColor(8) {
			return false
		}
		muted = true
	}
	return muted
}

func blankRows(rows []string) bool {
	for _, row := range rows {
		if strings.TrimSpace(row) != "" {
			return false
		}
	}
	return true
}

func textBetween(row string, from, caretX int) bool {
	line := []rune(row)
	for cell := from; cell < caretX; {
		index := RuneAtColumn(line, cell)
		if index >= len(line) {
			return false
		}
		if !unicode.IsSpace(line[index]) {
			return true
		}
		cell += ansi.StringWidth(string(line[index]))
	}
	return false
}

func RuneAtColumn(line []rune, column int) int {
	cell := 0
	for i, r := range line {
		next := cell + ansi.StringWidth(string(r))
		if column < next {
			return i
		}
		cell = next
	}
	return len(line)
}

// PromptRules binds the engine's prompt rules to one tool.
type PromptRules struct {
	Engine *Engine
	Tool   string
}

var shellPromptWithAttachedMarker = regexp.MustCompile(`^[a-zA-Z0-9_.-]+@[a-zA-Z0-9_.-]+:[^\s$#]*[$#]$`)

// EmptyShellPromptAtCaret recognizes a shell prompt whose marker touches
// the path. Captures can omit the separator and spaces typed after it,
// so the cursor must be exactly one cell past the marker.
func (r PromptRules) EmptyShellPromptAtCaret(row string, caretX int) bool {
	prompt := strings.TrimSuffix(row, " ")
	return r.Tool == "terminal" && shellPromptWithAttachedMarker.MatchString(prompt) &&
		caretX == ansi.StringWidth(prompt)+1
}

func (r PromptRules) InputPrefix(row string) (string, bool) {
	return r.Engine.InputPrefix(r.Tool, row)
}

func (r PromptRules) TextBeforeCaret(row string, caretX int) bool {
	return HasTextBeforeCaret(r.Engine, r.Tool, row, caretX)
}

func (r PromptRules) ComposerIsEmpty(row string) bool {
	return r.Engine.ComposerIsEmpty(r.Tool, row)
}

func (r PromptRules) MatchesActivityCutoff(row string) bool {
	return r.Engine.MatchesActivityCutoff(r.Tool, row)
}

func (r PromptRules) ParksItsCaret() bool { return r.Engine.ParksItsCaret(r.Tool) }
