package settings

import (
	"slices"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/ui/presentation"
	"github.com/charmbracelet/x/ansi"
)

// settings list prints the specs in this order; users and tests read it.
var listOrder = []string{
	DefaultToolSetting, ThemeSetting, ThemeAutoSetting, GlyphModeSetting, AgentIconsSetting, BackgroundSetting,
	ListDensitySetting, SessionLayoutSetting, HideHeaderSetting, HideStatsSetting, DiffLayoutSetting, ReviewScopeSetting,
	FocusKeySetting, ArrowStepSetting, ScrollStepSetting, MouseSetting, WorktreeSetting, BaseFetchSetting,
	CoordinationSetting, NotificationsSetting, NotifyFinishedSetting, CrashReportsSetting, NotifyCommandSetting,
	EditorSetting, HiddenToolsSetting,
}

func TestSpecsKeepTheirOrder(t *testing.T) {
	specs := Specs([]string{"claude"})
	keys := make([]string, len(specs))
	for i, spec := range specs {
		keys[i] = spec.Key
	}
	if !slices.Equal(keys, listOrder) {
		t.Fatalf("Specs order %v, want %v", keys, listOrder)
	}
}

// Every dialog row paints one line that carries its label, and every
// two-way row reads, writes and restores through the table.
func TestTableCoversEveryRow(t *testing.T) {
	s := openState(testContext())
	s.GlyphMode = presentation.GlyphModeNerd
	view := viewContext()
	view.Envs = []Env{{Name: "work"}}
	lines := map[int]string{}
	painted := 0
	for _, sec := range sections {
		s.Show(sec.fields[0])
		for i, line := range strings.Split(s.View(view).Body, "\n") {
			painted++
			lines[sec.fields[i]] = line
		}
	}
	if painted != FieldCount || len(lines) != FieldCount {
		t.Fatalf("the pages paint %d lines, %d of them distinct rows, for %d fields", painted, len(lines), FieldCount)
	}
	written := map[string]bool{}
	for _, value := range s.Values() {
		written[value.Key] = true
	}
	for _, setting := range table {
		if setting.Row == "" {
			continue
		}
		if !strings.Contains(lines[setting.Field], setting.Row) {
			t.Errorf("line %d does not carry %q: %q", setting.Field, setting.Row, lines[setting.Field])
		}
		if setting.saved() && !written[setting.Key] {
			t.Errorf("%s is never written by a save", setting.Key)
		}
		if setting.saved() && !setting.Proactive && !slices.Contains(ReadbackKeys, setting.Key) {
			t.Errorf("%s is never read back after a failed save", setting.Key)
		}
		if setting.Flag == nil {
			continue
		}
		for _, on := range []bool{true, false} {
			if setting.on(setting.spelling(on)) != on {
				t.Errorf("%s does not round-trip %v through %q", setting.Key, on, setting.spelling(on))
			}
		}
		if setting.on("") != setting.on(setting.Default) {
			t.Errorf("%s reads an unset value as %v, its default %q as %v", setting.Key, setting.on(""), setting.Default, setting.on(setting.Default))
		}
		restored := s
		restored.Restore([]Readback{{Key: setting.Key, Value: setting.True}}, "", nil, nil)
		if !*setting.Flag(&restored) || !restored.Flag(setting.Key) {
			t.Errorf("%s does not restore from %q", setting.Key, setting.True)
		}
	}
	for _, key := range FlagKeys() {
		if byKey(key).Flag == nil {
			t.Errorf("FlagKeys names %s, which has no flag", key)
		}
	}
	if FlagOn(HideStatsSetting, "on") != true || FlagOn(ThemeSetting, "nord") != false {
		t.Fatal("FlagOn does not read the table")
	}
}

func TestScrollStepMirrorsItsLines(t *testing.T) {
	for stored, want := range map[string]int{"10": 10, "1": 1, "": 3, "7": 3} {
		if got := Mirror(ScrollStepSetting, stored).ScrollStep; got != want {
			t.Errorf("Mirror(%q).ScrollStep = %d, want %d", stored, got, want)
		}
	}
}

func TestScrollStepRowUsesTheSingularForOneLine(t *testing.T) {
	for stored, want := range map[string]string{"1": "1 line", "3": "3 lines", "10": "10 lines"} {
		s := openState(testContext())
		s.ScrollStep = stored
		s.GlyphMode = presentation.GlyphModeNerd
		s.Show(FieldScrollStep)
		view := viewContext()
		_, at := paintedAt(t, &s, view, "scroll step")
		line := strings.Split(s.View(view).Body, "\n")[at]
		if !strings.Contains(line, want) || strings.Contains(line, want+"s") {
			t.Errorf("scroll step %q paints %q, want %q", stored, line, want)
		}
	}
}

func TestAgentIconsRowWaitsForNerdFontSymbols(t *testing.T) {
	ctx := testContext()
	s := openState(ctx)
	for mode, want := range map[presentation.GlyphMode]int{
		presentation.GlyphModeBasic: FieldBackground, presentation.GlyphModeAdvanced: FieldBackground, presentation.GlyphModeNerd: FieldAgentIcons,
	} {
		s.GlyphMode = mode
		s.Show(FieldGlyphs)
		shown := strings.Contains(s.View(viewContext()).Body, "agent icons")
		if s.Key(key("down"), ctx); s.Field != want || shown != (want == FieldAgentIcons) {
			t.Errorf("%s: row shown %v, down from symbols landed on %d, want %d", mode, shown, s.Field, want)
		}
	}
}

func TestSymbolsRowTakesTheCursorFromAHiddenAgentIconsRow(t *testing.T) {
	s := openState(testContext())
	s.GlyphMode = presentation.GlyphModeAdvanced
	s.Show(FieldAgentIcons)
	view := viewContext()
	view.InnerWidth = 80
	body := s.View(view).Body
	if want := presentation.GlyphsFor(view.GlyphMode).SelectionGlyph + " symbols"; !strings.Contains(ansi.Strip(body), want) {
		t.Fatalf("no row reads %q:\n%s", want, body)
	}
}
