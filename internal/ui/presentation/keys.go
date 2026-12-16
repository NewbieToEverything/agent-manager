package presentation

import "strings"

// KeyLabel formats manager-owned key hints, separately from user content
// and the one-cell marks used by rows and loaders.
func KeyLabel(mode GlyphMode, label string) string {
	if mode == GlyphModeNerd {
		return nerdKeys.Replace(label)
	}
	if mode.Effective() != GlyphModeBasic {
		return label
	}
	return strings.ReplaceAll(strings.ReplaceAll(label, "↵", "enter"), "⌫", "backspace")
}

// NavigationLabel formats fixed manager text before it is combined with user content.
func NavigationLabel(mode GlyphMode, label string) string {
	if mode == GlyphModeNerd {
		return nerdKeys.Replace(label)
	}
	if mode.Effective() != GlyphModeBasic {
		return label
	}
	return navigationLabels.Replace(label)
}

var navigationLabels = strings.NewReplacer("↑↓", "up/down", "←→", "left/right", "↑", "up", "↓", "down", "←", "left", "→", "right", "↕", "up/down")

var (
	nerdKeys  = strings.NewReplacer("↵", "\U000F0311", "⌫", "\U000F006E", "↑", "\U000F005D", "↓", "\U000F0045", "←", "\U000F004D", "→", "\U000F0054", "↕", "\U000F0E79")
	plainKeys = strings.NewReplacer("\U000F0311", "↵", "\U000F006E", "⌫", "\U000F005D", "↑", "\U000F0045", "↓", "\U000F004D", "←", "\U000F0054", "→", "\U000F0E79", "↕")
)

// PlainKeyLabel undoes the Nerd Font spelling, so a clicked label reads as keys.
func PlainKeyLabel(label string) string { return plainKeys.Replace(label) }

// NavigationSet includes variable-width directional fragments, separate from row marks.
type NavigationSet struct{ UpGlyph, DownGlyph, UpDownGlyph, ToGlyph string }

func NavigationFor(mode GlyphMode) NavigationSet {
	if mode.Effective() == GlyphModeBasic {
		return NavigationSet{UpGlyph: "^", DownGlyph: "v", UpDownGlyph: "^v", ToGlyph: "->"}
	}
	return NavigationSet{UpGlyph: NavigationLabel(mode, "↑"), DownGlyph: NavigationLabel(mode, "↓"), UpDownGlyph: NavigationLabel(mode, "↕"), ToGlyph: NavigationLabel(mode, "→")}
}
