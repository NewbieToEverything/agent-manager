package rail

import (
	"regexp"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/ui/presentation"
	"github.com/YoanWai/agent-manager/internal/ui/theme"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
)

func testRenderer() renderer {
	return renderer{ctx: RenderContext{GlyphMode: presentation.GlyphModeAdvanced, Theme: theme.Palettes[0]}, palette: newPalette(theme.Palettes[0])}
}

func TestCompactCellIsStatePicked(t *testing.T) {
	r := testRenderer()
	idle := Session{ID: "notes", Status: "idle", Prompt: "verify the staging deploy is healthy", PaneLine: "All quiet, nothing queued."}
	line := ansi.Strip(r.compactCell(idle, r.palette.subtle, 80))
	if line != "↳ All quiet, nothing queued." {
		t.Fatalf("an idle session that has spoken should quote its reply, not its task: %q", line)
	}
	idle.PaneLine = ""
	if line := ansi.Strip(r.compactCell(idle, r.palette.subtle, 80)); line != "❯ verify the staging deploy is healthy" {
		t.Fatalf("a silent idle session should name its task: %q", line)
	}
	waiting := Session{ID: "db", Status: "waiting", PaneLine: "Allow edits to router.go?"}
	if line := ansi.Strip(r.compactCell(waiting, r.palette.subtle, 80)); line != "↳ Allow edits to router.go?" {
		t.Fatalf("a waiting row should quote its question: %q", line)
	}
}

func TestTallRowQuotesTheReplyAndDashesWhenSilent(t *testing.T) {
	r := testRenderer()
	sess := Session{ID: "notes", Status: "idle", PaneLine: "All quiet, nothing queued."}
	lines := strings.Split(ansi.Strip(r.tallRow(sess, "head", "", "  ", false, 80, "")), "\n")
	if reply := strings.TrimSpace(lines[2]); reply != "↳ All quiet, nothing queued." {
		t.Fatalf("idle reply line = %q", reply)
	}
	sess.PaneLine = ""
	lines = strings.Split(ansi.Strip(r.tallRow(sess, "head", "", "  ", false, 80, "")), "\n")
	if reply := strings.TrimSpace(lines[2]); reply != "-" {
		t.Fatalf("silent idle reply line = %q, want a dash", reply)
	}
}

func TestTallRowTruncatesALongPrompt(t *testing.T) {
	r := testRenderer()
	sess := Session{ID: "notes", Status: "idle", Prompt: strings.Repeat("triage the flaky integration suite and report ", 10)}
	lines := strings.Split(r.tallRow(sess, "head", "idle", "  ", false, 80, ""), "\n")
	for _, line := range lines {
		if got := ansi.StringWidth(line); got > 80 {
			t.Fatalf("row line is %d wide, row is 80:\n%s", got, ansi.Strip(line))
		}
	}
	if prompt := ansi.Strip(lines[1]); !strings.Contains(prompt, "…") {
		t.Fatalf("long prompt should truncate with an ellipsis:\n%s", prompt)
	}
	if head := ansi.Strip(lines[0]); !strings.Contains(head, "idle") {
		t.Fatalf("meta should survive the long prompt:\n%s", head)
	}
}

func TestOnlyAnUnselectedDeadRowIsDimmedBesideItsRedMark(t *testing.T) {
	previous := lipgloss.ColorProfile()
	t.Cleanup(func() { lipgloss.SetColorProfile(previous) })
	lipgloss.SetColorProfile(termenv.TrueColor)
	r := testRenderer()
	r.ctx.MouseDisabled = true
	r.ctx.AgentIcons = map[string]string{"claude": "C"}
	sgr := func(hex string) string {
		before, _, _ := strings.Cut(lipgloss.NewStyle().Foreground(lipgloss.Color(hex)).Render("x"), "x")
		return before
	}
	subtle, red := sgr(r.ctx.Theme.Subtle), sgr(r.ctx.Theme.Errored)
	escapes := regexp.MustCompile("\x1b\\[[0-9;]+m")
	for _, tc := range []struct {
		name     string
		sess     Session
		selected bool
		dimmed   bool
		red      bool
	}{
		{"dead", Session{Status: "dead"}, false, true, false},
		{"dead terminal", Session{Status: "dead", IsShell: true}, false, true, false},
		{"live", Session{Status: "idle"}, false, false, false},
		{"errored", Session{Status: "errored"}, false, false, true},
		{"selected", Session{Status: "dead"}, true, false, true},
		{"reviving", Session{Status: "dead", Pending: "reviving"}, false, false, false},
		{"archived", Session{Status: "dead", Archived: true}, false, false, true},
	} {
		for _, reply := range []string{"", "done"} {
			for _, comfortable := range []bool{false, true} {
				r.ctx.ComfortableRows = comfortable
				sess := tc.sess
				sess.Name, sess.Tool, sess.Prompt, sess.PaneLine = "notes", "claude", "fix the thing", reply
				got := r.renderSession(treeRow{kind: SessionRow, sess: sess}, tc.selected, 80, "", "", "", "").text
				// The dead mark stays red on every row, so the rest is judged without it.
				rest := strings.Replace(got, red+r.glyphs().StatusGlyph("dead"), "", 1)
				if marked := rest != got; marked != (sess.Status == "dead" && sess.Pending == "") {
					t.Errorf("%s, reply %q, comfortable %t: red dead mark = %t", tc.name, reply, comfortable, marked)
				}
				dimmed := true
				for _, escape := range escapes.FindAllString(rest, -1) {
					if escape != subtle && escape != "\x1b[0m" {
						dimmed = false
					}
				}
				if nameDimmed := strings.Contains(got, subtle+"notes"); nameDimmed != tc.dimmed {
					t.Errorf("%s, reply %q, comfortable %t: name dimmed = %t, want %t", tc.name, reply, comfortable, nameDimmed, tc.dimmed)
				}
				if dimmed != tc.dimmed || strings.Contains(rest, red) != tc.red {
					t.Errorf("%s, reply %q, comfortable %t: dimmed = %t, want %t; red = %t, want %t",
						tc.name, reply, comfortable, dimmed, tc.dimmed, strings.Contains(rest, red), tc.red)
				}
			}
		}
	}
}
