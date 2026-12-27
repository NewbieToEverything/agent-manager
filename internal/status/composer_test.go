package status

import (
	"testing"

	"github.com/YoanWai/agent-manager/internal/config"
)

// A degenerate cutoff like ^ matches every row at zero width. InputPrefix
// refuses it for tools that did not declare a prefix, and the row-matcher
// behind MatchesActivityCutoff refuses it just the same, so neither door
// can stamp arbitrary rows as composer rows.
func TestDegenerateCutoffStampsNothing(t *testing.T) {
	engine, err := NewEngine(config.Config{CLIs: map[string]config.CLI{
		"degenerate": {Command: "x", ActivityCutoff: "^"},
	}})
	if err != nil {
		t.Fatalf("engine: %v", err)
	}
	if _, ok := engine.InputPrefix("degenerate", "any row at all"); ok {
		t.Fatal("a zero-width cutoff read as an input prefix")
	}
	if engine.MatchesActivityCutoff("degenerate", "any row at all") {
		t.Fatal("a zero-width cutoff read as a composer boundary")
	}
}

// An empty composer is the pristine placeholder or a bare marker, and the
// placeholder closes the row, so a draft that merely quotes it mid-text
// stays a draft. Row shapes measured live on command-code v1.33.0: the
// placeholder shows until the first prompt is typed, and a composer cleared
// afterwards paints "❯" with nothing after it for the rest of the session.
func TestComposerIsEmpty(t *testing.T) {
	engine, err := NewEngine(config.Config{CLIs: map[string]config.CLI{
		"command-code": {
			ActivityCutoff:      `(?m)^❯`,
			ComposerPlaceholder: "Ask your question...",
		},
	}})
	if err != nil {
		t.Fatalf("engine: %v", err)
	}
	if !engine.ComposerIsEmpty("command-code", "❯ Ask your question...") {
		t.Fatal("the pristine composer's placeholder was not recognised")
	}
	for _, row := range []string{"❯", "❯ ", "❯   "} {
		if !engine.ComposerIsEmpty("command-code", row) {
			t.Fatalf("a cleared composer %q did not read as empty", row)
		}
	}
	if engine.ComposerIsEmpty("command-code", "❯ fix the Ask your question... bug") {
		t.Fatal("a draft quoting the placeholder read as empty")
	}
	if engine.ComposerIsEmpty("command-code", "❯ retry Ask your question...") {
		t.Fatal("a draft ending with the placeholder read as empty")
	}
	// A tool that declares no placeholder never takes the parked-caret
	// path, so a bare marker of its own is not empty for this purpose.
	plain, err := NewEngine(config.Config{CLIs: map[string]config.CLI{
		"claude": {ActivityCutoff: `(?m)^❯`},
	}})
	if err != nil {
		t.Fatalf("engine: %v", err)
	}
	if plain.ComposerIsEmpty("claude", "❯ ") {
		t.Fatal("a tool without a declared placeholder took the parked-caret path")
	}
}

func TestInputPrefix(t *testing.T) {
	engine, err := NewEngine(config.Config{CLIs: map[string]config.CLI{
		"claude":     {ActivityCutoff: `(?m)^❯`},
		"gemini":     {ActivityCutoff: `(?m)^\s*[>!*] `},
		"unmarked":   {},
		"degenerate": {ActivityCutoff: `(?m)^`},
	}})
	if err != nil {
		t.Fatalf("engine: %v", err)
	}
	cases := []struct {
		name   string
		tool   string
		row    string
		prefix string
		ok     bool
	}{
		{"bare marker", "claude", "❯", "❯", true},
		{"marker with input", "claude", "❯ write a test", "❯", true},
		// The marker has to open the row: quoted mid-line it is content.
		{"quoted marker", "claude", "we use ❯ here", "", false},
		{"content row", "claude", "some output", "", false},
		// gemini's composer marker carries its own indent and trailing space.
		{"indented marker", "gemini", "  > hi", "  > ", true},
		{"shell mode marker", "gemini", "  ! ls", "  ! ", true},
		{"tool without a cutoff", "unmarked", "❯", "", false},
		{"unknown tool", "nosuch", "❯", "", false},
		// A cutoff that matches zero width marks no prompt: it would
		// otherwise stamp every row as one.
		{"zero-width cutoff", "degenerate", "any row at all", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			prefix, ok := engine.InputPrefix(c.tool, c.row)
			if prefix != c.prefix || ok != c.ok {
				t.Fatalf("InputPrefix = (%q, %v), want (%q, %v)", prefix, ok, c.prefix, c.ok)
			}
		})
	}
}

// The shipped terminal tool reads the stock prompts of the shells a
// terminal row runs, PowerShell's included: its path runs straight into
// the marker and may hold spaces.
func TestTerminalInputPrefixReadsShellPrompts(t *testing.T) {
	cfg, err := config.New(nil)
	if err != nil {
		t.Fatalf("built-in config: %v", err)
	}
	engine, err := NewEngine(cfg)
	if err != nil {
		t.Fatalf("engine: %v", err)
	}
	cases := []struct {
		name   string
		row    string
		prefix string
		ok     bool
	}{
		{"zsh", "yoan@mac ~ % ls", "yoan@mac ~ % ", true},
		{"bare marker", "$ ls", "$ ", true},
		{"powershell", `PS C:\Users\yoan> dir`, `PS C:\Users\yoan> `, true},
		{"powershell path with spaces", `PS C:\My Projects\api> `, `PS C:\My Projects\api> `, true},
		{"output row", "Directory: C:\\Users\\yoan", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			prefix, ok := engine.InputPrefix("terminal", c.row)
			if prefix != c.prefix || ok != c.ok {
				t.Fatalf("InputPrefix = (%q, %v), want (%q, %v)", prefix, ok, c.prefix, c.ok)
			}
		})
	}
}

// A tool whose composer row carries no marker can declare its own input
// line with input_prefix. Pi composes on a bare blank row and opencode on
// one of its blank gutter rows, so their declared prefixes are zero-width
// or blank-row wide on purpose: the guard that rejects a degenerate cutoff
// does not apply to a prefix written deliberately.
func TestInputPrefixOverride(t *testing.T) {
	engine, err := NewEngine(config.Config{CLIs: map[string]config.CLI{
		"pi":       {InputPrefix: `^$`},
		"opencode": {InputPrefix: `(?m)^\s*┃`},
		"marker":   {ActivityCutoff: `(?m)^❯`, InputPrefix: `^\s*›`},
		"zerocut":  {ActivityCutoff: `(?m)^`, InputPrefix: `^$`},
	}})
	if err != nil {
		t.Fatalf("engine: %v", err)
	}
	cases := []struct {
		name   string
		tool   string
		row    string
		prefix string
		ok     bool
	}{
		{"blank input row", "pi", "", "", true},
		{"typed input row", "pi", "xy", "", false},
		{"content row", "pi", "some output", "", false},
		{"blank gutter row", "opencode", "  ┃", "  ┃", true},
		// The match stops at the bar: a captured row keeps its trailing
		// blanks, and a prefix that swallowed them would sit to the right
		// of every caret. A draft on the row still matches the bar, so the
		// blanks-between-marker-and-caret check is what excludes it.
		{"gutter row holding a draft", "opencode", "  ┃  zz", "  ┃", true},
		{"gutter row holding output", "opencode", "  ┃  Build · Ox Alpha", "  ┃", true},
		{"override wins over cutoff", "marker", "› hi", "›", true},
		{"cutoff row without override match", "marker", "❯ hi", "", false},
		{"explicit prefix beats a degenerate cutoff", "zerocut", "", "", true},
		{"explicit zero-width stamps no content row", "zerocut", "text", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			prefix, ok := engine.InputPrefix(c.tool, c.row)
			if prefix != c.prefix || ok != c.ok {
				t.Fatalf("InputPrefix = (%q, %v), want (%q, %v)", prefix, ok, c.prefix, c.ok)
			}
		})
	}
}
