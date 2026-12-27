package omp

import (
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/status"
)

func TestMain(m *testing.M) { clitest.Main(m, fakes) }

func engine(t *testing.T) *status.Engine {
	t.Helper()
	return clitest.Engine(t, "omp", CLI)
}

func ompFrame(t *testing.T, name string) string {
	t.Helper()
	return clitest.Pane(t, name+".txt")
}

// omp 18.2.11 fixtures are captures of the real TUI in its default band
// composer, driven against a local OpenAI-compatible stub: the first-run
// splash and setup wizard, a fresh launch, streamed and finished turns, a
// tool approval dialog, a reply ending in a question, a provider error, a
// rate-limit retry, and a resumed session.
func TestOmpPanes(t *testing.T) {
	engine := engine(t)
	for _, tc := range []struct{ frame, want string }{
		{"splash", status.Waiting},
		{"setup-wizard", status.Waiting},
		{"launched", status.Finished},
		{"resting-draft", status.Finished},
		{"working", status.Working},
		{"finished", status.Finished},
		{"finished-slow", status.Finished},
		{"approval", status.Waiting},
		{"after-approve", status.Finished},
		{"question", status.Waiting},
		{"errored", status.Errored},
		{"retrying", status.Working},
		{"retrying-after-error", status.Working},
		{"resumed", status.Finished},
	} {
		t.Run(tc.frame, func(t *testing.T) {
			if got, _ := engine.Match("omp", ompFrame(t, tc.frame)); got != tc.want {
				t.Fatalf("Match(%s) = %q want %q", tc.frame, got, tc.want)
			}
		})
	}
}

// omp 18.4.2 fixtures are captures of the same flows on 18.4.2, which
// draws its key hints as glyphs (⏎, ⎋, ↑/↓) where 18.2.11 spelled them
// out: the splash, the setup wizard and the tool approval footer.
func TestOmp1842Panes(t *testing.T) {
	engine := engine(t)
	for _, tc := range []struct{ frame, want string }{
		{"splash", status.Waiting},
		{"setup-wizard", status.Waiting},
		{"launched", status.Finished},
		{"working", status.Working},
		{"finished", status.Finished},
		{"approval", status.Waiting},
		{"after-approve", status.Finished},
		{"question", status.Waiting},
	} {
		t.Run(tc.frame, func(t *testing.T) {
			if got, _ := engine.Match("omp", ompFrame(t, "18.4.2/"+tc.frame)); got != tc.want {
				t.Fatalf("Match(%s) = %q want %q", tc.frame, got, tc.want)
			}
		})
	}
}

// Shapes derived from the captures: a question or an error that a later
// turn answered, and a draft typed into the composer's gutter row.
func TestOmpPanesAcrossTurns(t *testing.T) {
	engine := engine(t)
	question := ompFrame(t, "question")
	answered := strings.Replace(question, " I can do that. Which file should I edit?\n",
		" I can do that. Which file should I edit?\n\n\n main.go\n\n\n Edited main.go.\n", 1)
	errored := ompFrame(t, "errored")
	recovered := strings.Replace(errored, " Dismissed when you send your next message.\n"+strings.Repeat("─", 110)+"\n",
		" Dismissed when you send your next message.\n"+strings.Repeat("─", 110)+"\n\n\n try again\n\n\n Done.\n", 1)
	if recovered == errored {
		t.Fatal("errored fixture lost its dismissable error box")
	}
	withDraft := func(pane, draft string) string {
		i := strings.LastIndex(pane, "\n╰─")
		return pane[:i] + "\n╰─ " + draft + strings.TrimPrefix(pane[i:], "\n╰─")
	}
	for _, tc := range []struct {
		name, pane, want string
	}{
		{"answered question", answered, status.Finished},
		{"error followed by a turn", recovered, status.Finished},
		{"draft under a running turn", withDraft(ompFrame(t, "working"), "and then the tests"), status.Working},
		{"draft answering a question", withDraft(question, "main.go"), status.Waiting},
		{"draft under an error", withDraft(errored, "retry"), status.Errored},
		{"draft ending in a question mark", withDraft(ompFrame(t, "finished"), "why?"), status.Finished},
		{"wrapped draft under a running turn", withDraft(ompFrame(t, "working"), "and then the tests\n   in the retry path"), status.Working},
		{"wrapped draft answering a question", withDraft(question, "main.go, and the\n   retry path too"), status.Waiting},
		{"wrapped draft under an error", withDraft(errored, "retry the\n   last step"), status.Errored},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, _ := engine.Match("omp", tc.pane); got != tc.want {
				t.Fatalf("Match(%s) = %q want %q", tc.name, got, tc.want)
			}
		})
	}
}

func TestOmpComposerRow(t *testing.T) {
	engine := engine(t)
	if !engine.MatchesActivityCutoff("omp", "╰─ a draft") {
		t.Fatal("the gutter row with a draft is not the input row")
	}
	if !engine.MatchesActivityCutoff("omp", "╰─") {
		t.Fatal("the empty gutter row is not the input row")
	}
	if engine.MatchesActivityCutoff("omp", "╰────────────────────╯") {
		t.Fatal("a tool box's bottom border reads as the input row")
	}
}

// omp draws its ╰─ marker on the first composer row only, so a draft that
// wraps leaves the caret on a markerless row; delivery must still hold.
func TestComposerHoldsAWrappedOmpDraft(t *testing.T) {
	engine := engine(t)
	wrapped := []string{
		" ⬢ model",
		"╰─ this is a long draft typed while the turn runs, long enough to wrap",
		"   the composer below the gutter",
	}
	read := func(rows []string, caretY int) bool {
		return status.ComposerHoldsDraft(engine, "omp", strings.Join(rows, "\n"), caretY)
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

// The composer rows are the ones omp was captured drawing.
func TestComposerTellsADraftFromTheHint(t *testing.T) {
	engine := engine(t)
	const italic, reset = "\x1b[3m", "\x1b[0m"
	cases := []struct {
		name   string
		styled []string
		caretY int
		want   bool
	}{
		{"omp tip docked right of an empty composer", []string{" π > model", "╰─" + strings.Repeat(" ", 40) + "\x1b[38;2;200;150;255m⇧⇥ " + italic + "\x1b[38;2;110;110;118mto change thinking effort" + reset}, 1, false},
		{"omp draft", []string{" π > model", "╰─ draft"}, 1, true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := status.ComposerHoldsDraft(engine, "omp", strings.Join(test.styled, "\n"), test.caretY); got != test.want {
				t.Fatalf("composer holds a draft = %v, want %v", got, test.want)
			}
		})
	}
}

// The panes captured without the composer's pens: the caret sits on the
// composer's marker row.
func TestComposerReadsTheCapturedPanes(t *testing.T) {
	engine := engine(t)
	cases := []struct {
		frame string
		want  bool
	}{
		{"18.4.2/launched.txt", false},
		{"18.4.2/finished.txt", false},
		{"resting-draft.txt", true},
	}
	for _, test := range cases {
		t.Run(test.frame, func(t *testing.T) {
			if got := clitest.ComposerHoldsDraft(t, engine, "omp", clitest.Pane(t, test.frame), false); got != test.want {
				t.Fatalf("composer holds a draft = %v, want %v", got, test.want)
			}
		})
	}
}
