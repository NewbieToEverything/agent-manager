package status

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/config"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

// tmux reports the cursor in display cells, so a wide rune ahead of it
// must not shift the drawn cursor off its cell.
func TestRuneAtColumn(t *testing.T) {
	cases := []struct {
		name   string
		line   string
		column int
		index  int
	}{
		{"ascii", "abc", 1, 1},
		{"after wide rune", "世界x", 4, 2},
		{"inside wide rune", "世界x", 1, 0},
		{"past end", "ab", 4, 2},
		{"empty line", "", 0, 0},
	}
	for _, c := range cases {
		if index := RuneAtColumn([]rune(c.line), c.column); index != c.index {
			t.Errorf("%s: RuneAtColumn(%q,%d) = %d, want %d",
				c.name, c.line, c.column, index, c.index)
		}
	}
}

func TestHasTextBeforeCaretProtectsDraftAndIgnoresPlaceholder(t *testing.T) {
	engine, err := NewEngine(config.Config{Tools: map[string]config.Tool{"agent": {InputPrefix: "^❯\\s"}}})
	testenv.Must(t, err)
	cases := []struct {
		name, row string
		caret     int
		want      bool
	}{
		{"empty prompt", "❯ ", 2, false},
		{"nonbreaking space", "❯ ", 2, false},
		{"draft before caret", "❯ q", 3, true},
		{"wide draft", "❯ 界", 4, true},
		{"placeholder after caret", "❯ Ask anything", 2, false},
		{"trimmed blanks", "❯ ", 5, false},
		{"output row", "final answer", 5, false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := HasTextBeforeCaret(engine, "agent", test.row, test.caret); got != test.want {
				t.Fatalf("draft before caret = %v, want %v", got, test.want)
			}
		})
	}
}

// omp draws its ╰─ marker on the first composer row only, so a draft that
// wraps leaves the caret on a markerless row; delivery must still hold.
func TestComposerHoldsAWrappedOmpDraft(t *testing.T) {
	cfg, err := config.Default()
	testenv.Must(t, err)
	engine, err := NewEngine(cfg)
	if err != nil {
		t.Fatalf("engine: %v", err)
	}
	wrapped := []string{
		" ⬢ model",
		"╰─ this is a long draft typed while the turn runs, long enough to wrap",
		"   the composer below the gutter",
	}
	read := func(rows []string, caretY int) bool {
		return ComposerHoldsDraft(engine, "omp", strings.Join(rows, "\n"), caretY)
	}
	if !read(wrapped, 2) {
		t.Fatal("a draft wrapped onto a second composer row was read as empty")
	}
	if !read([]string{" ⬢ model", "╰─ short draft"}, 1) {
		t.Fatal("a one-row draft was read as empty")
	}
	if read([]string{" ⬢ model", "╰─ "}, 1) {
		t.Fatal("an empty composer was read as a draft")
	}
	if read([]string{"", "   some output"}, 1) {
		t.Fatal("a row with no marker above it was read as a draft")
	}
}

// Rows captured from each CLI: a line break leaves the caret on a blank composer row, a parked caret holds no draft.
func TestComposerHoldsADraftThatEndsInALineBreak(t *testing.T) {
	cfg, err := config.Default()
	testenv.Must(t, err)
	engine, err := NewEngine(cfg)
	testenv.Must(t, err)
	rule := strings.Repeat("─", 80)
	band, lowerBand := strings.Repeat("▄", 80), strings.Repeat("▀", 80)
	voice := "── Voice input (alt(option)+v to start) " + strings.Repeat("─", 40)
	cases := []struct {
		name, tool string
		rows       []string
		caretY     int
		want       bool
	}{
		{"gemini wrapped draft", "gemini", []string{
			" Shift+Tab to accept edits                                         1 MCP server",
			band,
			" > Run this exact shell command once, replacing <name> with a short 2-4 word",
			"   kebab-case name for the broad feature or theme of this whole session (not",
			"   name from context, not a narrow step. Then continue.",
			"",
			lowerBand,
		}, 5, true},
		{"gemini draft opening on a blank line", "gemini", []string{band, " > ", "   second line", "", lowerBand}, 3, true},
		{"gemini blank line inside a draft", "gemini", []string{band, " > first line", "", "   third line", lowerBand}, 3, true},
		{"gemini empty composer", "gemini", []string{band, " > ", "", lowerBand}, 2, false},
		{"hermes wrapped draft", "hermes", []string{
			rule,
			"❯ Run this exact shell command once, replacing <name> with a short 2-4 word keba",
			"en continue.",
			"",
			rule,
		}, 3, true},
		{"hermes collapsed paste", "hermes", []string{
			rule,
			"❯ [Pasted text #1: 9 lines → /tmp/home/.hermes/pastes/paste_1_224143.txt]",
			"",
			rule,
		}, 2, true},
		{"muse draft under its marker row", "muse", []string{voice, "❯", "  hello world", rule}, 2, true},
		{"muse empty composer under its marker row", "muse", []string{voice, "❯", "  ", rule}, 2, false},
		{"cursor caret parked under its footer", "cursor", []string{
			"  → Plan, search, build anything",
			"",
			"  Auto",
			"  /tmp/w · main",
			"",
			"",
		}, 5, false},
		{"command-code caret parked under its footer", "command-code", []string{
			rule,
			"❯ Ask your question...",
			rule,
			"  ? for shortcuts · taste on",
			"",
			"",
		}, 5, false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := ComposerHoldsDraft(engine, test.tool, strings.Join(test.rows, "\n"), test.caretY); got != test.want {
				t.Fatalf("composer holds a draft = %v, want %v", got, test.want)
			}
		})
	}
}

// Rows shaped as tmux captures them with escapes: a pen is written where it
// changes, so the row above the composer's can set the pen it starts in.
// The composer rows are the ones each CLI was captured drawing. Nothing
// reads the caret's column, so a hint with the caret after it, as a tool
// caught part way through a redraw leaves it, reads the same.
func TestComposerTellsADraftFromTheHint(t *testing.T) {
	cfg, err := config.Default()
	testenv.Must(t, err)
	engine, err := NewEngine(cfg)
	testenv.Must(t, err)
	const faint, italic, gray, inverse, reset = "\x1b[2m", "\x1b[3m", "\x1b[90m", "\x1b[7m", "\x1b[0m"
	rule := strings.Repeat("─", 40)
	cases := []struct {
		name, tool string
		styled     []string
		caretY     int
		want       bool
	}{
		{"claude faint hint", "claude", []string{"\x1b[38;5;244m" + rule, "\x1b[39m❯\u00a0" + faint + `Try "fix lint errors"` + reset}, 1, false},
		{"claude faint suggestion in other words", "claude", []string{rule, "❯\u00a0" + faint + "run the tests again" + reset}, 1, false},
		{"claude draft", "claude", []string{"\x1b[38;5;244m" + rule, "\x1b[39m❯\u00a0fix the login bug"}, 1, true},
		{"claude collapsed paste", "claude", []string{rule, "\x1b[39m❯\u00a0[Pasted text #1 +6 lines]"}, 1, true},
		{"claude faint pen carried from the row above", "claude", []string{faint + rule, "❯\u00a0" + `Try "fix lint errors"` + reset}, 1, false},
		{"claude draft whose pen the row above reset", "claude", []string{faint + rule + reset, "❯\u00a0fix the login bug"}, 1, true},
		{"claude opening example with no pens, as under NO_COLOR", "claude", []string{rule, "❯\u00a0" + `Try "fix lint errors"`}, 1, false},
		{"claude draft with no pens", "claude", []string{rule, "❯\u00a0fix the login bug"}, 1, true},
		{"claude bare marker", "claude", []string{faint + rule + reset, "❯\u00a0"}, 1, false},
		{"claude shell mode, whose row carries no prompt marker and is not read", "claude", []string{rule, "!\u00a0ls", rule}, 1, false},
		{"antigravity bright-black hint", "antigravity", []string{rule, "\x1b[94m>\x1b[39m " + gray + "Auto mode: edits & safe commands auto-approved (shift+tab to cycle)\x1b[39m"}, 1, false},
		{"antigravity draft", "antigravity", []string{rule, "\x1b[94m>\x1b[39m fix the login bug"}, 1, true},
		{"opencode hint words in a theme color", "opencode", []string{"  ┃", "  ┃  \x1b[38;2;128;128;128mAsk anything… \"Fix a TODO\"\x1b[39m", "  ┃", "  ╹▀▀▀"}, 1, false},
		{"opencode draft", "opencode", []string{"  ┃", "  ┃  \x1b[38;2;238;238;238mfix the login bug", "  ┃", "  ╹▀▀▀"}, 1, true},
		{"opencode blank last line of a draft", "opencode", []string{"  ┃", "  ┃  fix the login bug", "  ┃  ", "  ┃", "  ╹▀▀▀"}, 2, true},
		{"pi blank row under its rule", "pi", []string{faint + rule + reset, inverse + " " + reset, faint + rule}, 1, false},
		{"pi one-letter draft under the painted caret", "pi", []string{faint + rule + reset, inverse + "f" + reset, faint + rule}, 1, true},
		{"grok empty box", "grok", []string{"  ╭" + rule + "╮", "  │ ❯" + strings.Repeat(" ", 38) + "│", "  ╰" + rule + "╯"}, 1, false},
		{"grok draft in its box", "grok", []string{"  ╭" + rule + "╮", "  │ ❯ Unsent draft" + strings.Repeat(" ", 25) + "│", "  ╰" + rule + "╯"}, 1, true},
		{"omp tip docked right of an empty composer", "omp", []string{" π > model", "╰─" + strings.Repeat(" ", 40) + "\x1b[38;2;200;150;255m⇧⇥ " + italic + "\x1b[38;2;110;110;118mto change thinking effort" + reset}, 1, false},
		{"omp draft", "omp", []string{" π > model", "╰─ draft"}, 1, true},
		{"hermes italic hint", "hermes", []string{rule, "❯ \x1b[38;2;85;85;85m" + italic + "Find and fix a failing test" + reset, rule}, 1, false},
		{"hermes draft", "hermes", []string{rule, "❯ fix the login bug", rule}, 1, true},
		{"kiro hint words", "kiro", []string{rule, "›  ask a question or describe a task ↵"}, 1, false},
		{"kiro hint in other words, drawn in color 8 of 256", "kiro", []string{rule, "›  \x1b[38;5;8mrunning shell command · ctrl+c to cancel\x1b[39m"}, 1, false},
		{"kiro draft", "kiro", []string{rule, "› draft text not sent"}, 1, true},
		{"cursor faint hint under its painted caret, caret parked below", "cursor", []string{"  → " + inverse + "A" + reset + faint + "dd a follow-up — /plan to review and build" + reset, "", "  Auto", "", ""}, 4, false},
		{"cursor draft, caret parked below", "cursor", []string{"  → fix the login bug", "", "  Auto", "", ""}, 4, true},
		{"command-code draft, caret parked below", "command-code", []string{rule, "❯ fix the login bug", rule, "  ? for shortcuts", "", ""}, 5, true},
		{"caret below the captured rows of an empty composer", "claude", []string{rule, "❯\u00a0"}, 5, false},
		{"caret below the captured rows of a parked draft", "command-code", []string{"❯ fix the login bug", "", "  ? for shortcuts"}, 6, true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := ComposerHoldsDraft(engine, test.tool, strings.Join(test.styled, "\n"), test.caretY); got != test.want {
				t.Fatalf("composer holds a draft = %v, want %v", got, test.want)
			}
		})
	}
}

// The panes captured from the CLIs whose composer was not captured with
// its pens: the caret sits on the composer's marker row, or, for cursor,
// parked on a blank row below its footer.
func TestComposerReadsTheCapturedPanes(t *testing.T) {
	cfg, err := config.Default()
	testenv.Must(t, err)
	engine, err := NewEngine(cfg)
	testenv.Must(t, err)
	cases := []struct {
		tool, frame string
		parked      bool
		want        bool
	}{
		{"cursor", "cursor/2026.10.19-6bbf2c4/idle.txt", true, false},
		{"cursor", "cursor/2026.10.19-6bbf2c4/resting.txt", true, false},
		{"cursor", "cursor/2026.10.19-6bbf2c4/draft.txt", true, true},
		{"kiro", "kiro/3.1.0/idle.txt", false, false},
		{"kiro", "kiro/3.1.0/finished.txt", false, false},
		{"kiro", "kiro/3.1.0/draft.txt", false, true},
		{"grok", "grok/1.0.50/finished-de-locale.txt", false, false},
		{"grok", "grok/1.0.50/minimal-two-prompts.txt", false, false},
		{"grok", "grok/1.0.46/queued.txt", false, false},
		{"grok", "grok/1.0.46/queued-draft.txt", false, true},
		{"omp", "omp/18.4.2/launched.txt", false, false},
		{"omp", "omp/18.4.2/finished.txt", false, false},
		{"omp", "omp/resting-draft.txt", false, true},
	}
	for _, test := range cases {
		t.Run(test.frame, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join("testdata", filepath.FromSlash(test.frame)))
			testenv.Must(t, err)
			rows := strings.Split(strings.TrimRight(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n"), "\n")
			caretY := len(rows) - 1
			for ; caretY >= 0; caretY-- {
				if _, ok := engine.InputPrefix(test.tool, rows[caretY]); ok {
					break
				}
			}
			if caretY < 0 {
				t.Fatalf("no composer row in the frame")
			}
			if test.parked {
				rows = append(rows, "", "")
				caretY = len(rows) - 1
			}
			if got := ComposerHoldsDraft(engine, test.tool, strings.Join(rows, "\n"), caretY); got != test.want {
				t.Fatalf("composer holds a draft = %v, want %v", got, test.want)
			}
		})
	}
}
