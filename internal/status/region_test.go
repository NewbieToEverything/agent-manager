package status

import (
	"regexp"
	"slices"
	"testing"
)

func TestChromeBlockRows(t *testing.T) {
	for _, tc := range []struct {
		name    string
		pattern string
		lines   []string
		want    []bool
	}{
		{
			name:    "ordinary block ends at blank",
			pattern: `^Help improve Grok|^\s+❯ `,
			lines:   []string{"Help improve Grok", "  details", "", "reply"},
			want:    []bool{true, true, false, false},
		},
		{
			name:    "prompt inside ordinary block",
			pattern: `^Help improve Grok|^\s+❯ `,
			lines:   []string{"Help improve Grok", "     ❯ prompt", "", "       continued", "     reply"},
			want:    []bool{true, true, true, true, false},
		},
		{
			name:    "prompt crosses blank and ends at equal indent",
			pattern: `^\s+❯ `,
			lines:   []string{"     ❯ prompt", "", "       second paragraph", "     reply"},
			want:    []bool{true, true, true, false},
		},
		{
			name:    "prompt ends at lesser indent",
			pattern: `^\s+❯ `,
			lines:   []string{"     ❯ prompt", "       continuation", "    reply"},
			want:    []bool{true, true, false},
		},
		{
			name:    "prompt reaches end of pane",
			pattern: `^\s+❯ `,
			lines:   []string{"     ❯ prompt", "", "       continuation"},
			want:    []bool{true, true, true},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := toolRules{
				chromeBlock:    regexp.MustCompile(tc.pattern),
				activityCutoff: regexp.MustCompile(`^❯`),
			}
			if got := tr.chromeBlockRows(tc.lines); !slices.Equal(got, tc.want) {
				t.Fatalf("chromeBlockRows(%q) = %v, want %v", tc.lines, got, tc.want)
			}
		})
	}
}
