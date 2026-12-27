package settings

import "testing"

func TestEditorRowStepsThroughAutoFoundAndCustom(t *testing.T) {
	row := NewEditorRow("", nil)
	if got := row.Label(); got != "auto" {
		t.Fatalf("before the probe answers the row reads %q, want auto", got)
	}
	row.ApplyProbe(EditorsProbe{Found: []string{"code", "zed"}, Auto: "code"})
	for _, want := range []string{"auto · code", "code", "zed", "custom", "auto · code"} {
		if got := row.Label(); got != want {
			t.Fatalf("label = %q, want %q", got, want)
		}
		row.cycle(1)
	}
	row.cycle(-1)
	row.cycle(-1)
	if got := row.Label(); got != "custom" || row.Line() != "" {
		t.Fatalf("stepping back from auto should land on custom, got %q line %q", got, row.Line())
	}
}

func TestEditorRowPlacesTheStoredLine(t *testing.T) {
	probe := EditorsProbe{Found: []string{"code", "zed"}, Auto: "code"}
	for _, tc := range []struct{ stored, label string }{
		{"zed", "zed"},
		{"code -n", "custom · code -n"},
		{"subl", "custom · subl"},
	} {
		row := NewEditorRow(tc.stored, nil)
		if got := row.Line(); got != tc.stored {
			t.Fatalf("%s: line before the probe = %q", tc.stored, got)
		}
		row.ApplyProbe(probe)
		if got := row.Label(); got != tc.label {
			t.Errorf("%s: label = %q, want %q", tc.stored, got, tc.label)
		}
		if got := row.Line(); got != tc.stored {
			t.Errorf("%s: line = %q, the probe must not change the choice", tc.stored, got)
		}
	}
}

func TestEditorRowSaysWhenAutoFindsNothing(t *testing.T) {
	row := NewEditorRow("", nil)
	row.ApplyProbe(EditorsProbe{})
	if got := row.Label(); got != "auto · none found" {
		t.Fatalf("label = %q", got)
	}
}

// Custom holds no command until ↵ keeps one. Leaving before that writes
// nothing over the stored editor, and an empty line kept with ↵ is auto.
func TestCustomEditorWithoutACommandKeepsTheStoredOne(t *testing.T) {
	ctx := testContext()
	for name, tc := range map[string]struct {
		keys []string
		want string
	}{
		"only stepped to":        {nil, "code"},
		"still typing":           {[]string{"enter", "v", "i"}, "code"},
		"typing cancelled":       {[]string{"enter", "v", "i", "esc"}, "code"},
		"command kept":           {[]string{"enter", "v", "i", "enter"}, "vi"},
		"typing over a kept one": {[]string{"enter", "v", "i", "enter", "enter", "m"}, "vi"},
		"empty line kept":        {[]string{"enter", "enter"}, ""},
	} {
		s := FromSnapshot(Snapshot{Values: map[string]string{EditorSetting: "code"}, Editors: &EditorsProbe{Found: []string{"code"}}, Tools: ctx.Tools, Theme: "classic"})
		s.MarkBaseline()
		s.Show(FieldEditor)
		if press(&s, ctx, "right"); !s.Editor.Custom() {
			t.Fatalf("test setup: right from code lands on %q", s.Editor.Label())
		}
		press(&s, ctx, tc.keys...)
		stored := "code"
		for _, value := range s.ChangedValues() {
			if value.Key == EditorSetting {
				stored = value.Value
			}
		}
		if stored != tc.want {
			t.Errorf("%s: a save leaves the editor at %q, want %q", name, stored, tc.want)
		}
	}
}
