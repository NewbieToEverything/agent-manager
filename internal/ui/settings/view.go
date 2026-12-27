package settings

import (
	"slices"
	"strings"

	"github.com/YoanWai/agent-manager/internal/keybind"
	"github.com/YoanWai/agent-manager/internal/ui/presentation"
	uitheme "github.com/YoanWai/agent-manager/internal/ui/theme"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

type Styles struct {
	Value, Subtle, Muted, Key, Annotation lipgloss.Style
	// Marker is the focused row's caret; Focused its label.
	Marker, Focused lipgloss.Style
	// Action is an unfocused call-to-action label; ActionText its words.
	Action, ActionText lipgloss.Style
}

// ViewContext is what painting reads from the root: the live key tables,
// the release facts, the room the key picker scrolls in, the styles, and
// the root's text-field renderer, which marks the IME cursor. Chrome is the
// rows the card spends around a body with this hint.
type ViewContext struct {
	GlyphMode     presentation.GlyphMode
	Session, List keybind.Table
	// Envs are the environment profiles the shell defined, which the
	// dialog lists and never edits.
	Envs            []Env
	Version, Latest string
	Applying        bool
	Height          int
	InnerWidth      int
	Chrome          func(hint [][2]string) int
	Styles          Styles
	TextInput       func(textinput.Model) string
	TextArea        func(textarea.Model) string
}

type Card uint8

const (
	// Flex grows with its rows; Fixed keeps the default width; Confirm asks
	// the Question with Consequence under it.
	Flex Card = iota
	Fixed
	Confirm
)

type Frame struct {
	Card        Card
	Title       string
	Body        string
	Hints       [][2]string
	Question    string
	Consequence string
	Answer      string
	Destructive bool
}

func (s *State) View(ctx ViewContext) Frame {
	chrome := presentation.ChromeFor(ctx.GlyphMode)
	if s.Prompts.open {
		return s.Prompts.view(ctx)
	}
	if s.CLIPicker {
		return s.viewCLIPicker(ctx)
	}
	if s.KeyPicker {
		return s.viewKeyPicker(ctx)
	}
	if !s.SectionOpen {
		return s.viewSections(ctx)
	}
	// The environments row appears once a profile exists: most people never
	// define one, and every row they never use crowds the ones they do. A
	// failed save can also put back the symbols that hide agent icons.
	s.envsHidden = len(ctx.Envs) == 0
	s.leaveHidden()
	st := ctx.Styles
	toolValue := ""
	if len(s.ToolNames) > 0 {
		toolValue = s.ToolNames[s.ToolIndex]
	}
	lead := func(field int, name string) string {
		marker := "  "
		labelStyle := st.Value
		if s.Field == field {
			marker = st.Marker.Render(presentation.GlyphsFor(ctx.GlyphMode).SelectionGlyph + " ")
			labelStyle = st.Focused
		}
		return marker + presentation.PadRight(labelStyle.Render(name), 18)
	}
	row := func(field int, name, value string) string {
		return lead(field, name) + st.Subtle.Render(chrome.ChoiceLeftGlyph+" ") + st.Value.Render(value) + st.Subtle.Render(" "+chrome.ChoiceRightGlyph)
	}
	// An action row: enter runs it, so it carries no picker arrows.
	actionRow := func(field int, name, action string) string {
		return lead(field, name) + st.Key.Render(presentation.KeyLabel(ctx.GlyphMode, "↵")) + st.Muted.Render(" "+action)
	}
	// Report and suggest stay accent-colored even when unfocused so the
	// actions read as a call-to-action among the picker rows above them.
	ctaLead := func(field int, name string) string {
		marker := "  "
		labelStyle := st.Action
		if s.Field == field {
			marker = st.Marker.Render(presentation.GlyphsFor(ctx.GlyphMode).SelectionGlyph + " ")
			labelStyle = st.Focused
		}
		return marker + presentation.PadRight(labelStyle.Render(name), 18)
	}
	ctaRow := func(field int, name, action string) string {
		return ctaLead(field, name) + st.Key.Render(presentation.KeyLabel(ctx.GlyphMode, "↵")) + " " + st.ActionText.Render(action)
	}
	label := func(field int) string { return byField[field].Row }
	editorLine := row(FieldEditor, label(FieldEditor), s.Editor.Label())
	if s.Editor.typing {
		presentation.FitInput(&s.Editor.input, ctx.InnerWidth-21)
		editorLine = lead(FieldEditor, label(FieldEditor)) + ctx.TextInput(s.Editor.input)
	}
	g := presentation.GlyphsFor(s.GlyphMode)
	glyphLabel := "Compatible"
	if s.GlyphMode.Effective() != presentation.GlyphModeBasic {
		glyphLabel = "Advanced"
	}
	if s.GlyphMode == presentation.GlyphModeNerd {
		glyphLabel = "Nerd Font"
	}
	palette := uitheme.Palettes[s.ThemeIndex]
	symbolsRow := row(FieldGlyphs, label(FieldGlyphs), glyphLabel) + "  " + g.WorkingGlyph + " " + g.WaitingGlyph + " " + g.ReorderGrip + " " + g.BranchGlyph + " " + g.InboxGlyph
	statusMarks := g.StatusGlyph("errored") + " " + g.StatusGlyph("dead")
	if ansi.StringWidth(symbolsRow+"  "+statusMarks) <= ctx.InnerWidth {
		statusMark := lipgloss.NewStyle().Foreground(lipgloss.Color(palette.Errored))
		symbolsRow += "  " + statusMark.Render(statusMarks)
	}
	if ctx.InnerWidth < 36 {
		style := st.Value
		if s.Field == FieldGlyphs {
			style = st.Key
		}
		symbolsRow = style.Render(label(FieldGlyphs) + " <" + glyphLabel + ">")
	}
	mark := pageMark(ctx.GlyphMode)
	fields := s.rows()
	lines := make([]string, 0, len(fields))
	for _, field := range fields {
		switch field {
		case FieldTool:
			lines = append(lines, row(FieldTool, label(FieldTool), toolValue))
		case FieldTheme:
			lines = append(lines, row(FieldTheme, label(FieldTheme), palette.Name)+"  "+themeSwatch(palette))
		case FieldGlyphs:
			lines = append(lines, symbolsRow)
		case FieldReviewScope:
			lines = append(lines, row(FieldReviewScope, label(FieldReviewScope), reviewScopeLabel(s.ReviewScope)))
		case FieldScrollStep:
			unit := " lines"
			if s.ScrollStep == "1" {
				unit = " line"
			}
			lines = append(lines, row(FieldScrollStep, label(FieldScrollStep), s.ScrollStep+unit))
		case FieldEditor:
			lines = append(lines, editorLine)
		case FieldKeybindings:
			lines = append(lines, actionRow(FieldKeybindings, "keybindings"+mark, keybindingsSummary(ctx.Session, ctx.List)))
		case FieldCLIs:
			lines = append(lines, actionRow(FieldCLIs, label(FieldCLIs)+mark, "show or hide for new sessions"))
		case FieldPrompts:
			lines = append(lines, actionRow(FieldPrompts, "saved prompts"+mark, "manage named instructions"))
		case FieldEnvs:
			lines = append(lines, lead(FieldEnvs, "environments")+st.Muted.Render(envSummary(ctx.Envs)))
		case FieldSetup:
			lines = append(lines, actionRow(FieldSetup, "first-run setup", "walk through it again"))
		case FieldDocs:
			lines = append(lines, ctaRow(FieldDocs, "docs", "open the docs"))
		case FieldBugReport:
			lines = append(lines, ctaRow(FieldBugReport, "report a bug", "open the bug report form"))
		case FieldFeatureRequest:
			lines = append(lines, ctaRow(FieldFeatureRequest, "suggest a change", "open the feature request form"))
		case FieldUpdate:
			lines = append(lines, versionRow(ctx, lead, actionRow))
		case FieldArrowStep:
			name := presentation.KeyLabel(ctx.GlyphMode, label(FieldArrowStep))
			if ctx.GlyphMode.Effective() == presentation.GlyphModeBasic {
				name = "arrow step in/out"
			}
			lines = append(lines, row(FieldArrowStep, name, presentation.NavigationLabel(ctx.GlyphMode, arrowStepLabel(s.ArrowStep))))
		default:
			setting := byField[field]
			lines = append(lines, row(field, setting.Row, presentation.KeyLabel(ctx.GlyphMode, setting.label(*setting.Flag(s)))))
		}
	}
	move := [2]string{presentation.NavigationLabel(ctx.GlyphMode, "↑↓"), "field"}
	hint := [][2]string{move, {presentation.NavigationLabel(ctx.GlyphMode, "←→/↵"), "change"}}
	switch s.Field {
	case FieldGlyphs:
		hint = [][2]string{move, {presentation.NavigationLabel(ctx.GlyphMode, "←→/↵/click"), "symbols"}}
	case FieldSetup:
		hint = [][2]string{move, {"↵", "open the setup"}}
	case FieldDocs:
		hint = [][2]string{move, {"↵", "open the docs"}}
	case FieldBugReport, FieldFeatureRequest:
		hint = [][2]string{move, {"↵", "open form"}}
	case FieldCLIs:
		hint = [][2]string{move, {"↵", "manage CLIs"}}
	case FieldPrompts:
		hint = [][2]string{move, {"↵", "saved prompts"}}
	case FieldEnvs:
		hint = [][2]string{move}
	case FieldKeybindings:
		hint = [][2]string{move, {"↵", "change the keys"}}
	case FieldEditor:
		if s.Editor.custom {
			hint = [][2]string{move, {presentation.NavigationLabel(ctx.GlyphMode, "←→"), "change"}, {"↵", "type the command"}}
		}
	case FieldUpdate:
		hint = [][2]string{move}
		if ctx.Latest != "" && !ctx.Applying {
			hint = append(hint, [2]string{"↵", "update"})
		}
	}
	hint = append(hint, explainHint, [2]string{"esc", "back"})
	if s.Editor.typing {
		hint = [][2]string{{"↵", "keep"}, {"esc", "cancel"}}
	}
	return Frame{Card: Flex, Title: presentation.GlyphsFor(ctx.GlyphMode).SettingsGlyph + " " + sections[s.Section].label, Body: s.fitRows(ctx, fields, lines, s.Field, hint), Hints: hint}
}

// fitRows windows the rows that fit, held still while the focused row stays
// on screen, and records what each painted line shows. ids names the field,
// or on the section list the section, each row paints.
func (s *State) fitRows(ctx ViewContext, ids []int, rows []string, cursor int, hint [][2]string) string {
	room := max(ctx.Height-ctx.Chrome(hint), 1)
	explain := s.explain(ctx, ids, cursor, room)
	room -= len(explain)
	s.first = presentation.Follow(s.first, slices.Index(ids, cursor), len(rows), min(room, len(rows)))
	rows = rows[s.first:min(s.first+room, len(rows))]
	s.glyphWidth = 0
	s.lines.Reset()
	for i, row := range rows {
		id := ids[s.first+i]
		s.lines.Show(id, 1)
		if s.SectionOpen && id == FieldGlyphs {
			s.glyphWidth = ansi.StringWidth(row)
		}
	}
	return strings.Join(append(rows, explain...), "\n")
}

// versionRow is the focusable version line: when a newer release is known
// it is an action row that starts the same in-place update as the messages
// modal's u key.
func versionRow(ctx ViewContext, lead func(int, string) string, actionRow func(int, string, string) string) string {
	if ctx.Applying {
		label := ctx.Latest
		if label == "" {
			label = "update"
		}
		return lead(FieldUpdate, "version") + ctx.Styles.Marker.Render(presentation.GlyphsFor(ctx.GlyphMode).DownloadGlyph+" downloading "+label+"…")
	}
	if ctx.Latest != "" {
		return actionRow(FieldUpdate, "version "+ctx.Version, "update to "+ctx.Latest)
	}
	return lead(FieldUpdate, "version") + ctx.Styles.Value.Render(ctx.Version)
}

func (s *State) viewCLIPicker(ctx ViewContext) Frame {
	st := ctx.Styles
	var b strings.Builder
	s.lines.Reset()
	for i, name := range s.CLINames {
		marker := "  "
		labelStyle := st.Value
		if s.CLICursor == i {
			marker = st.Marker.Render(presentation.GlyphsFor(ctx.GlyphMode).SelectionGlyph + " ")
			labelStyle = st.Focused
		}
		box := "[x]"
		if s.CLIHidden[name] {
			box = "[ ]"
		}
		b.WriteString(marker)
		b.WriteString(labelStyle.Render(box + " " + name))
		b.WriteByte('\n')
		s.lines.Show(i, 1)
	}
	// Request row matches other settings actions; the note below is not focusable.
	reqFocused := s.CLICursor >= len(s.CLINames)
	reqMarker := "  "
	reqLabel := st.Muted.Render("request CLI support")
	if reqFocused {
		reqMarker = st.Marker.Render(presentation.GlyphsFor(ctx.GlyphMode).SelectionGlyph + " ")
		reqLabel = st.Focused.Render("request CLI support")
	}
	b.WriteByte('\n')
	b.WriteString(reqMarker)
	b.WriteString(st.Key.Render(presentation.KeyLabel(ctx.GlyphMode, "↵")))
	b.WriteString(" ")
	b.WriteString(reqLabel)
	b.WriteString(st.Muted.Render("  open a GitHub issue"))
	b.WriteByte('\n')
	b.WriteString(st.Subtle.Render("  * more will be supported soon!"))
	s.lines.Skip(1)
	s.lines.Show(len(s.CLINames), 1)
	hint := [][2]string{{presentation.NavigationLabel(ctx.GlyphMode, "↑↓"), "move"}, {"space/↵", "toggle"}, {"esc", "back"}}
	if reqFocused {
		hint = [][2]string{{presentation.NavigationLabel(ctx.GlyphMode, "↑↓"), "move"}, {"↵", "open request issue"}, {"esc", "back"}}
	}
	// Fixed card width: short checkbox rows must not stretch a wide empty panel.
	return Frame{Card: Fixed, Title: presentation.GlyphsFor(ctx.GlyphMode).SettingsGlyph + " CLIs", Body: strings.TrimRight(b.String(), "\n"), Hints: hint}
}

// themeSwatch previews a palette as a run of blocks, so a theme can be
// picked by eye rather than by name.
func themeSwatch(t uitheme.Theme) string {
	var b strings.Builder
	for _, hex := range []string{t.Accent, t.Accent2, t.Working, t.Waiting, t.Finished, t.Errored} {
		b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color(hex)).Render("█"))
	}
	return b.String()
}

func CurrentStyles() Styles {
	return Styles{
		Value:      uitheme.ValueStyle(),
		Subtle:     uitheme.SubtleStyle(),
		Muted:      uitheme.MutedStyle(),
		Key:        uitheme.KeyStyle(),
		Annotation: uitheme.AnnotationStyle(),
		Marker:     lipgloss.NewStyle().Foreground(uitheme.ColorAccent()),
		Focused:    lipgloss.NewStyle().Foreground(uitheme.ColorAccent()).Bold(true),
		Action:     lipgloss.NewStyle().Foreground(uitheme.ColorAccent2()).Bold(true),
		ActionText: lipgloss.NewStyle().Foreground(uitheme.ColorAccent2()),
	}
}
