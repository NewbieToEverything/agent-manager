package settings

import (
	"slices"

	"github.com/YoanWai/agent-manager/internal/ui/presentation"
	tea "github.com/charmbracelet/bubbletea"
)

// section is one line of the list Settings opens on, and the rows its page
// holds in the order they paint.
type section struct {
	label   string
	explain string
	fields  []int
}

var sections = []section{
	{"Theme / appearance", "Colors, symbols, and how the session list looks.", []int{FieldTheme, FieldThemeAuto, FieldGlyphs, FieldAgentIcons, FieldBackground, FieldDensity, FieldSessionLayout, FieldHeader, FieldStats}},
	{"Review", "How review opens the changes of a session.", []int{FieldLayout, FieldReviewScope}},
	{"Input", "Keys, the wheel and the mouse.", []int{FieldFocusKey, FieldArrowStep, FieldScrollStep, FieldMouse, FieldKeybindings}},
	{"Sessions", "What new sessions start with, and the editor.", []int{FieldTool, FieldWorktree, FieldBaseFetch, FieldCoordination, FieldEditor, FieldCLIs, FieldPrompts, FieldEnvs}},
	{"Notifications", "When a session may call for your attention.", []int{FieldNotify, FieldNotifyFinish}},
	{"About / help", "The setup, docs, feedback, updates and crash reports.", []int{FieldSetup, FieldDocs, FieldBugReport, FieldFeatureRequest, FieldUpdate, FieldCrashReports}},
}

// Show opens the page that holds field, with the cursor on it.
func (s *State) Show(field int) {
	s.Section = slices.IndexFunc(sections, func(sec section) bool { return slices.Contains(sec.fields, field) })
	s.SectionOpen = true
	s.Field = field
}

// Depth is how many pages are open over the section list.
func (s *State) Depth() int {
	switch {
	case s.CLIPicker || s.KeyPicker || s.Prompts.open:
		return 2
	case s.SectionOpen:
		return 1
	}
	return 0
}

// LeaveSection goes from a page's rows to the section list, so a click off
// the card closes it whole. A page opened from a row still takes its own esc.
func (s *State) LeaveSection() {
	if !s.CLIPicker && !s.KeyPicker && !s.Prompts.open {
		s.SectionOpen = false
	}
}

// StayAt keeps the place from was at, for a dialog rebuilt under the user.
func (s *State) StayAt(from State) {
	s.Section, s.SectionOpen, s.Field, s.Explain = from.Section, from.SectionOpen, from.Field, from.Explain
}

// hidden reports a row the dialog leaves out: environments without a profile,
// and agent icons without the symbols that draw them.
func (s *State) hidden(field int) bool {
	return field == FieldEnvs && s.envsHidden ||
		field == FieldAgentIcons && s.GlyphMode != presentation.GlyphModeNerd
}

// rows are the fields the open page shows.
func (s *State) rows() []int {
	return slices.DeleteFunc(slices.Clone(sections[s.Section].fields), s.hidden)
}

// leaveHidden moves the cursor off a row that just hid, to the one above it:
// no section starts with a row that hides.
func (s *State) leaveHidden() {
	if s.hidden(s.Field) {
		fields := sections[s.Section].fields
		s.Field = fields[slices.Index(fields, s.Field)-1]
	}
}

// step moves the cursor a row within the open page.
func (s *State) step(delta int) {
	rows := s.rows()
	s.Field = rows[(slices.Index(rows, s.Field)+delta+len(rows))%len(rows)]
}

// sectionKey runs one key on the section list.
func (s *State) sectionKey(msg tea.KeyMsg) Result {
	switch msg.String() {
	case "up", "k":
		s.Section = (s.Section + len(sections) - 1) % len(sections)
	case "down", "j":
		s.Section = (s.Section + 1) % len(sections)
	case "enter":
		s.Show(sections[s.Section].fields[0])
	case "esc":
		return Result{Exit: Save}
	}
	return Result{}
}

// clickSection opens the section painted on line.
func (s *State) clickSection(line int) Result {
	if at, ok := s.lines.At(line); ok {
		s.Show(sections[at].fields[0])
	}
	return Result{}
}

// pageMark follows the name of a row that opens a page of its own.
func pageMark(mode presentation.GlyphMode) string {
	return " " + presentation.GlyphsFor(mode).GroupClosedGlyph
}

var explainHint = [2]string{"?", "explain"}

func (s *State) viewSections(ctx ViewContext) Frame {
	st := ctx.Styles
	glyphs := presentation.GlyphsFor(ctx.GlyphMode)
	ids, lines := make([]int, len(sections)), make([]string, len(sections))
	for i, sec := range sections {
		ids[i] = i
		label := sec.label + pageMark(ctx.GlyphMode)
		lines[i] = "  " + st.Value.Render(label)
		if i == s.Section {
			lines[i] = st.Marker.Render(glyphs.SelectionGlyph+" ") + st.Focused.Render(label)
		}
	}
	hint := [][2]string{{presentation.NavigationLabel(ctx.GlyphMode, "↑↓"), "section"}, {"↵", "open"}, explainHint, {"esc", "save and close"}}
	return Frame{Card: Flex, Title: glyphs.SettingsGlyph + " Settings", Body: s.fitRows(ctx, ids, lines, s.Section, hint), Hints: hint}
}
