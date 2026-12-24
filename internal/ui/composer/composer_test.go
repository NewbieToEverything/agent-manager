package composer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/YoanWai/agent-manager/internal/testenv"
	"github.com/YoanWai/agent-manager/internal/ui/spawn"
)

// newComposer is a composer detached from any screen, so the chip logic can
// be exercised without a model behind it. Focused like the real ones: a
// blurred textarea drops the key setValue steers the caret with.
func newComposer(value string) *Composer {
	in := textarea.New()
	in.CharLimit = 0
	in.ShowLineNumbers = false
	in.SetWidth(60)
	in.SetHeight(5)
	in.Focus()
	in.SetValue(value)
	return &Composer{Input: in, CharLimit: DefaultCharLimit, MaxRows: 5}
}

func setCursorAt(t *testing.T, c *Composer, offset int) {
	t.Helper()
	if strings.Contains(c.Input.Value(), "\n") {
		t.Fatal("setCursorAt places the caret on a single-row value only")
	}
	c.Input.SetCursor(offset)
	if got := c.CursorOffset(); got != offset {
		t.Fatalf("caret at %d, want %d", got, offset)
	}
}

func TestComposerTokenSpansNeedAnAttachmentBehindThem(t *testing.T) {
	c := newComposer("see " + Token(1) + " and " + Token(2))
	c.Attachments = []Attachment{{ID: 1, Path: "/tmp/a.png"}}

	spans := c.tokenSpans()
	if len(spans) != 1 || spans[0].id != 1 {
		t.Fatalf("only the pasted chip is a span, got %+v", spans)
	}
	if start := len("see "); spans[0].start != start || spans[0].end != start+len(Token(1)) {
		t.Fatalf("span = %+v, want the token's own offsets", spans[0])
	}
	// The second token is text the user typed that merely looks like a chip,
	// so it neither steps nor deletes as one, and it sends as itself.
	if _, ok := c.tokenEndingAt(len(c.Input.Value())); ok {
		t.Fatal("typed token-shaped text should not read as a chip")
	}
	if got := c.Message(); got != "see /tmp/a.png and "+Token(2) {
		t.Fatalf("message = %q", got)
	}
}

func TestComposerCursorOffsetCountsWholeRows(t *testing.T) {
	c := newComposer("first line\nsecond line")
	c.Input.CursorEnd()
	if got, want := c.CursorOffset(), len("first line\nsecond line"); got != want {
		t.Fatalf("offset = %d, want %d", got, want)
	}
	if got, want := c.cursorColumn(), len("second line"); got != want {
		t.Fatalf("column = %d, want %d — the column is within its own row", got, want)
	}
}

func TestComposerWithPaddingOnlyTakesBackSpacingThePasteAdded(t *testing.T) {
	// A paste between two words adds a space on each side, and removing the
	// chip gives both back so the sentence reads as it did.
	padded := newComposer("this " + Token(1) + " that")
	padded.Attachments = []Attachment{{ID: 1, Path: "/tmp/a.png", LeadPad: true, TrailPad: true}}
	runes := []rune(padded.Input.Value())
	span := padded.withPadding(padded.tokenSpans()[0], runes)
	if span.start != len("this") || span.end != len("this "+Token(1)+" ") {
		t.Fatalf("padded span = %+v, want both added spaces", span)
	}

	// A paste onto whitespace adds none, so the spacing around it belongs to
	// the text and stays.
	bare := newComposer("this " + Token(1) + " that")
	bare.Attachments = []Attachment{{ID: 1, Path: "/tmp/a.png"}}
	runes = []rune(bare.Input.Value())
	plain := bare.tokenSpans()[0]
	if got := bare.withPadding(plain, runes); got != plain {
		t.Fatalf("span = %+v, want the token alone at %+v", got, plain)
	}
}

// A chip pasted in and then removed leaves the text it was pasted into
// exactly as it was, whichever spacing the paste had to add.
func TestComposerPasteAndRemoveRoundTripsTheText(t *testing.T) {
	for _, tc := range []struct{ name, text string }{
		{"between words", "look now"},
		{"mid-word", "looknow"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newComposer(tc.text)
			setCursorAt(t, c, len("look"))
			c.Attachments = []Attachment{{ID: 1}}
			c.insertToken(&c.Attachments[0])
			if got := c.Input.Value(); got != "look "+Token(1)+" now" {
				t.Fatalf("pasted value = %q", got)
			}

			c.removeToken(c.tokenSpans()[0])
			if got := c.Input.Value(); got != tc.text {
				t.Fatalf("value = %q, want the text back as %q", got, tc.text)
			}
			if got := c.CursorOffset(); got != len("look") {
				t.Fatalf("caret at %d, want where the chip was", got)
			}
			if len(c.Attachments) != 0 {
				t.Fatalf("the chip's attachment should go with it: %+v", c.Attachments)
			}
		})
	}
}

func TestComposerRoomForTokenGuardsTheCharLimit(t *testing.T) {
	c := newComposer("")
	// Two runes past the token are the spacing insertToken may add.
	c.CharLimit = len(Token(1)) + 2
	if !c.roomForToken(1) {
		t.Fatal("a token that exactly fits should be allowed")
	}
	c.Input.SetValue("x")
	if c.roomForToken(1) {
		t.Fatal("a token that would be truncated must be refused")
	}

	// No limit is no guard.
	c.CharLimit = 0
	c.Input.CharLimit = 0
	if !c.roomForToken(1) {
		t.Fatal("an unlimited prompt always has room")
	}
}

func TestComposerRuneLimitHandlesCJKAndSanitizesCRLFAndTabs(t *testing.T) {
	h := &fakeHost{}
	c := newComposer("")
	c.CharLimit = 10

	// 10 CJK runes fit exactly even though display width is 20.
	c.TypeKeyOn(h, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("一二三四五六七八九十"), Paste: true})
	if got := c.Input.Value(); got != "一二三四五六七八九十" {
		t.Fatalf("value = %q, want 10 CJK runes", got)
	}
	if len(h.errs) != 0 {
		t.Fatalf("unexpected err: %v", h.errs)
	}

	// One more rune at the limit is refused with an explicit error.
	c.TypeKeyOn(h, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	if len(h.errs) != 1 || !strings.Contains(h.errs[0], "prompt limit reached") {
		t.Fatalf("errs = %v, want prompt limit reached", h.errs)
	}

	// CRLF normalizes to a single LF and tab expands to 4 spaces consistently.
	h = &fakeHost{}
	c = newComposer("")
	c.CharLimit = 10
	c.TypeKeyOn(h, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a\r\nb\tc"), Paste: true})
	if got := c.Input.Value(); got != "a\nb    c" {
		t.Fatalf("sanitized value = %q, want %q", got, "a\nb    c")
	}
	if len(h.errs) != 0 {
		t.Fatalf("unexpected err: %v", h.errs)
	}
}

func TestComposerInsertSavedOnRefusesWhenFull(t *testing.T) {
	h := &fakeHost{}
	c := newComposer(strings.Repeat("x", DefaultCharLimit))
	c.Input.CursorEnd()
	if c.InsertSavedOn(h, spawn.Saved{Name: "sig", Text: strings.Repeat("y", 3000)}) {
		t.Fatal("InsertSavedOn must refuse when prompt is full")
	}
	if len(c.Saved) != 0 {
		t.Fatalf("refused saved chip must not be recorded: %+v", c.Saved)
	}
	if len(h.errs) == 0 || !strings.Contains(h.errs[0], "prompt is full") {
		t.Fatalf("errs = %v, want prompt is full error", h.errs)
	}
}

func TestComposerMessageExpandsSavedPromptPastCharLimit(t *testing.T) {
	c := newComposer("")
	big := strings.Repeat("z", DefaultCharLimit+500)
	if !c.InsertSavedOn(&fakeHost{}, spawn.Saved{Name: "big", Text: big}) {
		t.Fatal("InsertSavedOn should accept a chip that fits the draft limit")
	}
	if got := c.Message(); got != big {
		t.Fatalf("expanded message length = %d, want %d", len(got), len(big))
	}
}

// The value here spans two rows on purpose: setValue rewinds through the
// InputBegin binding, and anything that only reaches the start of the
// caret's own row leaves the head typed into the wrong line.
func TestComposerSetValueLeavesTheCaretWhereItWasAsked(t *testing.T) {
	c := newComposer("")
	c.setValue("first line\nsecond line", len("first line\nsecond"))
	if got := c.Input.Value(); got != "first line\nsecond line" {
		t.Fatalf("value = %q", got)
	}
	if got := c.CursorOffset(); got != len("first line\nsecond") {
		t.Fatalf("caret at %d, want mid-word on the second row", got)
	}

	// Out-of-range offsets clamp rather than panic on the rune slice.
	c.setValue("short", 99)
	if got := c.CursorOffset(); got != len("short") {
		t.Fatalf("caret at %d, want the end of the value", got)
	}
}

func TestComposerSnapCursorOutOfTokenFollowsAStepsDirection(t *testing.T) {
	c := newComposer("go " + Token(1) + " now")
	c.Attachments = []Attachment{{ID: 1, Path: "/tmp/a.png"}}
	span := c.tokenSpans()[0]

	setCursorAt(t, c, span.end-2)
	c.snapCursorOutOfToken(snapBack)
	if got := c.CursorOffset(); got != span.start {
		t.Fatalf("caret at %d, want the chip's start at %d", got, span.start)
	}

	setCursorAt(t, c, span.start+2)
	c.snapCursorOutOfToken(snapForward)
	if got := c.CursorOffset(); got != span.end {
		t.Fatalf("caret at %d, want the chip's end at %d", got, span.end)
	}
}

func TestComposerSnapCursorOutOfTokenTakesTheNearerEdge(t *testing.T) {
	c := newComposer("go " + Token(1) + " now")
	c.Attachments = []Attachment{{ID: 1, Path: "/tmp/a.png"}}
	span := c.tokenSpans()[0]

	setCursorAt(t, c, span.start+2)
	c.snapCursorOutOfToken(snapNearest)
	if got := c.CursorOffset(); got != span.start {
		t.Fatalf("caret at %d, want the chip's start at %d", got, span.start)
	}

	setCursorAt(t, c, span.end-2)
	c.snapCursorOutOfToken(snapNearest)
	if got := c.CursorOffset(); got != span.end {
		t.Fatalf("caret at %d, want the chip's end at %d", got, span.end)
	}

	// A caret outside every chip is left alone.
	setCursorAt(t, c, 1)
	c.snapCursorOutOfToken(snapNearest)
	if got := c.CursorOffset(); got != 1 {
		t.Fatalf("caret at %d, want it untouched outside a chip", got)
	}
}

func TestComposerPruneReleasesChipsCutByABulkEdit(t *testing.T) {
	first := tempImage(t, "first.png")
	second := tempImage(t, "second.png")
	c := newComposer("keep " + Token(1) + " and " + Token(2))
	c.Attachments = []Attachment{{ID: 1, Path: first}, {ID: 2, Path: second}}

	c.Input.SetValue("keep " + Token(2))
	c.prune()
	if len(c.Attachments) != 1 || c.Attachments[0].ID != 2 {
		t.Fatalf("attachments = %+v, want only the chip still in the text", c.Attachments)
	}
	if !fileGone(first) {
		t.Fatal("a chip cut out of the text should take its temp file with it")
	}
	if fileGone(second) {
		t.Fatal("the surviving chip's file must stay: the agent still opens it")
	}

	c.Release()
	if len(c.Attachments) != 0 || !fileGone(second) {
		t.Fatalf("release should empty the prompt's images: %+v", c.Attachments)
	}
}

func TestComposerInsertTokenSpacesOffTheWordsAroundIt(t *testing.T) {
	c := newComposer("look now")
	setCursorAt(t, c, len("look"))
	att := Attachment{ID: 1}
	c.insertToken(&att)
	if got := c.Input.Value(); got != "look "+Token(1)+" now" {
		t.Fatalf("value = %q, want the chip spaced off both words", got)
	}
	if !att.LeadPad || att.TrailPad {
		t.Fatalf("padding = lead %v trail %v, want only the space it added", att.LeadPad, att.TrailPad)
	}
}

func tempImage(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	testenv.Must(t, os.WriteFile(path, []byte("png-bytes"), 0o644))
	return path
}

func fileGone(path string) bool {
	_, err := os.Stat(path)
	return os.IsNotExist(err)
}

func TestComposerDisplayRowsMatchTheTextarea(t *testing.T) {
	values := []string{
		"",
		"x",
		"1234567890",
		"1234567890\nx",
		"one two three four five six seven eight nine ten eleven twelve",
		"averyveryverylongwordthatcannotwrapanywhereatall and more",
		"日本語のテキストをここに書きます日本語のテキストをここに書きます",
		"emoji 🎉🎉🎉🎉🎉🎉🎉🎉🎉🎉🎉🎉 done",
		"\n\n\nlast",
		"first\n\nthird line that is long enough to wrap around the box\n",
		strings.Repeat("word ", 40),
		strings.Repeat("ab ", 33) + "\n" + strings.Repeat("x", 31),
	}
	for _, width := range []int{5, 8, 12, 13, 22, 40} {
		for _, value := range values {
			c := newComposer("")
			c.Input.EndOfBufferCharacter = '~'
			c.Input.SetWidth(width)
			c.Input.SetValue(value)
			_, total := c.DisplayRows()
			c.Input.SetHeight(200)
			lines := strings.Split(ansi.Strip(c.Input.View()), "\n")
			content := 0
			for content < len(lines) && !strings.Contains(lines[content], "~") {
				content++
			}
			if value == "" {
				content = 1
			}
			if total != content {
				t.Errorf("width %d value %q: displayRows total %d, textarea paints %d rows", width, value, total, content)
			}
			c.Input.SetValue("")
			c.Input.InsertString(value)
			_ = c.updateInput(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'<'}, Alt: true})
			prev, _ := c.DisplayRows()
			if prev != 0 {
				t.Errorf("width %d value %q: caret at start on row %d", width, value, prev)
			}
			for range len([]rune(value)) {
				_ = c.updateInput(tea.KeyMsg{Type: tea.KeyRight})
				row, _ := c.DisplayRows()
				if row < prev || row > prev+1 {
					t.Errorf("width %d value %q: caret jumped from row %d to %d", width, value, prev, row)
				}
				prev = row
			}
			if value != "" && prev != total-1 {
				t.Errorf("width %d value %q: caret at end on row %d of %d", width, value, prev, total)
			}
		}
	}
}

type fakeHost struct {
	errs    []string
	cleared int
}

func (h *fakeHost) ReportErr(text string) { h.errs = append(h.errs, text) }

func (h *fakeHost) ClearErr() { h.cleared++ }

// A clipboard result lands through the composer's host alone: a path fills
// its chip, and a failed read reports and takes the chip back out.
func TestComposerAcceptsImagesThroughAFakeHost(t *testing.T) {
	h := &fakeHost{}
	c := newComposer("look ")
	c.Input.CursorEnd()
	c.Gen = 3
	if _, handled := c.ChipKey(h, Quick, tea.KeyMsg{Type: tea.KeyCtrlV}); !handled || len(c.Attachments) != 1 {
		t.Fatalf("ctrl+v did not reserve a chip: %+v", c.Attachments)
	}
	first, shot := c.Attachments[0].ID, t.TempDir()+"/shot.png"
	c.AcceptImage(h, PasteImageMsg{Target: Quick, Gen: 3, ID: first, Path: shot}, true)
	if c.Attachments[0].Path != shot || h.cleared != 2 {
		t.Fatalf("path = %q cleared = %d", c.Attachments[0].Path, h.cleared)
	}
	if _, handled := c.ChipKey(h, Quick, tea.KeyMsg{Type: tea.KeyCtrlV}); !handled {
		t.Fatal("second paste not handled")
	}
	second := c.Attachments[1].ID
	c.AcceptImage(h, PasteImageMsg{Target: Quick, Gen: 3, ID: second, Err: os.ErrPermission}, true)
	if len(c.Attachments) != 1 || len(h.errs) != 1 {
		t.Fatalf("a failed read should drop its chip and report: %+v %v", c.Attachments, h.errs)
	}
}

func TestComposerLimitIgnoresInputCharLimit(t *testing.T) {
	c := newComposer("")
	c.CharLimit = 0
	c.Input.CharLimit = 5
	if got := c.limit(); got != 0 {
		t.Fatalf("limit() = %d, want 0 (Composer.CharLimit controls limit)", got)
	}
	c.CharLimit = 10
	if got := c.limit(); got != 10 {
		t.Fatalf("limit() = %d, want 10", got)
	}
}

func TestComposerSanitizeMatchesTextareaRuneutil(t *testing.T) {
	got := sanitizeInput("a\r\nb\tc\x07\ufffdd")
	want := "a\nb    cd"
	if got != want {
		t.Fatalf("sanitizeInput = %q, want %q", got, want)
	}

	h := &fakeHost{}
	c := newComposer("")
	c.CharLimit = 10
	c.TypeKeyOn(h, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a\r\nb\tc\x07\ufffdd"), Paste: true})
	if c.Input.Value() != want {
		t.Fatalf("value = %q, want %q", c.Input.Value(), want)
	}
	if len(h.errs) != 0 {
		t.Fatalf("unexpected errors for sanitized length %d <= 10: %v", len([]rune(want)), h.errs)
	}
}

func TestComposerWideCharBoundary(t *testing.T) {
	h := &fakeHost{}
	c := newComposer("")
	c.CharLimit = DefaultCharLimit
	exact := strings.Repeat("中", DefaultCharLimit)
	c.TypeKeyOn(h, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(exact), Paste: true})
	if got := len([]rune(c.Input.Value())); got != DefaultCharLimit {
		t.Fatalf("exact CJK rune count = %d, want %d", got, DefaultCharLimit)
	}
	if len(h.errs) != 0 {
		t.Fatalf("exact 2000 CJK runes should succeed without error, got %v", h.errs)
	}

	c2 := newComposer("")
	c2.CharLimit = DefaultCharLimit
	h2 := &fakeHost{}
	over := strings.Repeat("中", DefaultCharLimit+1)
	c2.AcceptTextOn(h2, PasteTextMsg{
		Target: Quick,
		Gen:    c2.Gen,
		Inner:  tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(over), Paste: true},
	}, true)
	if got := len([]rune(c2.Input.Value())); got != DefaultCharLimit {
		t.Fatalf("overflow CJK rune count = %d, want %d", got, DefaultCharLimit)
	}
	if len(h2.errs) != 1 || !strings.Contains(h2.errs[0], "truncated") {
		t.Fatalf("overflow CJK paste errs = %v, want truncation warning", h2.errs)
	}
}

func TestComposerFullImageProbeReportsErrorAndCleansUp(t *testing.T) {
	orig := CaptureImage
	t.Cleanup(func() { CaptureImage = orig })
	shot := tempImage(t, "full-probe.png")
	CaptureImage = func() (string, error) { return shot, nil }

	h := &fakeHost{}
	c := newComposer(strings.Repeat("x", DefaultCharLimit))
	c.CharLimit = DefaultCharLimit
	c.Input.CursorEnd()

	cmd, handled := c.ChipKey(h, Quick, tea.KeyMsg{Type: tea.KeyCtrlV})
	if !handled || cmd == nil {
		t.Fatalf("full prompt ctrl+v should probe image clipboard: handled=%v cmd=%v", handled, cmd)
	}
	msg, ok := cmd().(PasteImageMsg)
	if !ok || msg.ID != 0 {
		t.Fatalf("expected probe PasteImageMsg{ID: 0}, got %#v", msg)
	}
	c.AcceptImage(h, msg, true)
	if len(c.Attachments) != 0 {
		t.Fatalf("no attachment should be reserved: %+v", c.Attachments)
	}
	if strings.Contains(c.Input.Value(), "[Image") {
		t.Fatal("no image token should be inserted")
	}
	if !fileGone(shot) {
		t.Fatal("probe temp image file should be deleted")
	}
	if len(h.errs) != 1 || !strings.Contains(h.errs[0], "prompt is full") {
		t.Fatalf("errs = %v, want prompt is full", h.errs)
	}
}

func TestComposerFullTextPasteReportsLimitAndNearFullSucceeds(t *testing.T) {
	h := &fakeHost{}
	c := newComposer("")
	c.CharLimit = DefaultCharLimit
	nearFull := strings.Repeat("a", 1989)
	c.AcceptTextOn(h, PasteTextMsg{
		Target: Quick,
		Gen:    c.Gen,
		Inner:  tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(nearFull), Paste: true},
	}, true)
	if got := len([]rune(c.Input.Value())); got != 1989 {
		t.Fatalf("near-full paste rune count = %d, want 1989", got)
	}
	if len(h.errs) != 0 {
		t.Fatalf("near-full paste should not error, got %v", h.errs)
	}

	c.AcceptTextOn(h, PasteTextMsg{
		Target: Quick,
		Gen:    c.Gen,
		Inner:  tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(strings.Repeat("b", 20)), Paste: true},
	}, true)
	if got := len([]rune(c.Input.Value())); got != DefaultCharLimit {
		t.Fatalf("overflow paste rune count = %d, want %d", got, DefaultCharLimit)
	}
	if len(h.errs) != 1 || !strings.Contains(h.errs[0], "truncated") {
		t.Fatalf("overflow paste errs = %v, want truncation warning", h.errs)
	}

	c.AcceptTextOn(h, PasteTextMsg{
		Target: Quick,
		Gen:    c.Gen,
		Inner:  tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("z"), Paste: true},
	}, true)
	if len(h.errs) != 2 || !strings.Contains(h.errs[1], "limit reached") {
		t.Fatalf("full paste errs = %v, want limit reached", h.errs)
	}
}

func fullPromptForTest() string {
	full := strings.Repeat("word ", 399) + "abcde"
	if got := len([]rune(full)); got != DefaultCharLimit {
		panic("fullPromptForTest length mismatch")
	}
	return full
}

func altRuneKey(r rune) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}, Alt: true}
}

func startFullProbe(t *testing.T, c *Composer, h Host) {
	t.Helper()
	cmd, handled := c.ChipKey(h, Quick, tea.KeyMsg{Type: tea.KeyCtrlV})
	if !handled || cmd == nil {
		t.Fatalf("ctrl+v at the prompt limit should start a probe: handled=%v cmd=%v", handled, cmd)
	}
}

func TestComposerEditingShortcutsWorkAtLimit(t *testing.T) {
	full := fullPromptForTest()
	end := DefaultCharLimit

	t.Run("alt+b moves backward", func(t *testing.T) {
		h := &fakeHost{}
		c := newComposer(full)
		c.Input.CursorEnd()
		c.TypeKeyOn(h, altRuneKey('b'))
		if len(h.errs) != 0 {
			t.Fatalf("alt+b at the limit reported %v, want no limit error", h.errs)
		}
		if got := c.Input.Value(); got != full {
			t.Fatalf("alt+b changed the prompt to %d runes", len([]rune(got)))
		}
		if c.CursorOffset() >= end {
			t.Fatalf("alt+b left the caret at %d, want before %d", c.CursorOffset(), end)
		}
	})

	t.Run("alt+f moves forward", func(t *testing.T) {
		h := &fakeHost{}
		c := newComposer(full)
		setCursorAt(t, c, 0)
		c.TypeKeyOn(h, altRuneKey('f'))
		if len(h.errs) != 0 {
			t.Fatalf("alt+f at the limit reported %v, want no limit error", h.errs)
		}
		if got := c.Input.Value(); got != full {
			t.Fatal("alt+f changed the prompt")
		}
		if c.CursorOffset() == 0 {
			t.Fatal("alt+f did not move the caret")
		}
	})

	t.Run("alt+< and alt+> jump to the edges", func(t *testing.T) {
		h := &fakeHost{}
		c := newComposer(full)
		c.Input.CursorEnd()
		c.TypeKeyOn(h, altRuneKey('<'))
		if len(h.errs) != 0 {
			t.Fatalf("alt+< at the limit reported %v, want no limit error", h.errs)
		}
		if c.CursorOffset() != 0 {
			t.Fatalf("alt+< left the caret at %d, want 0", c.CursorOffset())
		}
		c.TypeKeyOn(h, altRuneKey('>'))
		if len(h.errs) != 0 {
			t.Fatalf("alt+> at the limit reported %v, want no limit error", h.errs)
		}
		if c.CursorOffset() != end {
			t.Fatalf("alt+> left the caret at %d, want %d", c.CursorOffset(), end)
		}
		if got := c.Input.Value(); got != full {
			t.Fatal("edge navigation changed the prompt")
		}
	})

	t.Run("alt+d deletes a word and typing resumes", func(t *testing.T) {
		h := &fakeHost{}
		c := newComposer(full)
		setCursorAt(t, c, 0)
		c.TypeKeyOn(h, altRuneKey('d'))
		if len(h.errs) != 0 {
			t.Fatalf("alt+d at the limit reported %v, want no limit error", h.errs)
		}
		deleted := c.Input.Value()
		if deleted == full || len([]rune(deleted)) >= end {
			t.Fatalf("alt+d did not delete a word: runes=%d", len([]rune(deleted)))
		}
		c.TypeKeyOn(h, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
		if len(h.errs) != 0 {
			t.Fatalf("typing after alt+d reported %v, want no error", h.errs)
		}
		if got := c.Input.Value(); !strings.HasPrefix(got, "x") || len([]rune(got)) != len([]rune(deleted))+1 {
			t.Fatalf("typing after alt+d gave %q", got)
		}
	})

	t.Run("plain rune still refused at limit", func(t *testing.T) {
		h := &fakeHost{}
		c := newComposer(full)
		c.Input.CursorEnd()
		c.TypeKeyOn(h, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
		if len(h.errs) != 1 || !strings.Contains(h.errs[0], "limit reached") {
			t.Fatalf("plain rune at the limit errors = %v, want limit reached", h.errs)
		}
		if c.Input.Value() != full {
			t.Fatal("plain rune at the limit changed the prompt")
		}
	})

	t.Run("unbound alt combination still respects limit", func(t *testing.T) {
		h := &fakeHost{}
		c := newComposer(full)
		c.Input.CursorEnd()
		c.TypeKeyOn(h, altRuneKey('q'))
		if len(h.errs) != 1 || !strings.Contains(h.errs[0], "limit reached") {
			t.Fatalf("unbound alt+q at the limit errors = %v, want limit reached", h.errs)
		}
		if c.Input.Value() != full {
			t.Fatal("unbound alt+q at the limit changed the prompt")
		}
	})
}

func TestComposerAltBindingsSurviveBelowLimit(t *testing.T) {
	h := &fakeHost{}
	c := newComposer("hello world")
	c.Input.CursorEnd()
	c.TypeKeyOn(h, altRuneKey('b'))
	if len(h.errs) != 0 {
		t.Fatalf("alt+b below the limit reported %v", h.errs)
	}
	if c.Input.Value() != "hello world" {
		t.Fatalf("alt+b inserted text, value = %q", c.Input.Value())
	}
	if c.CursorOffset() == 0 || c.CursorOffset() >= len("hello world") {
		t.Fatalf("alt+b caret = %d, want inside the prompt", c.CursorOffset())
	}
}

func TestComposerFullProbePendingInPastingAndFallsBackToText(t *testing.T) {
	origRead := ReadClipboardText
	t.Cleanup(func() { ReadClipboardText = origRead })
	ReadClipboardText = func() tea.Msg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("hello"), Paste: true}
	}

	h := &fakeHost{}
	nearFull := strings.Repeat("a", DefaultCharLimit-11) // 1989: no room for a token
	c := newComposer(nearFull)
	c.Input.CursorEnd()
	startFullProbe(t, c, h)
	if !c.Pasting() || c.pendingProbes != 1 {
		t.Fatalf("pending=%d Pasting=%v, want a tracked probe", c.pendingProbes, c.Pasting())
	}
	if len(c.Attachments) != 0 {
		t.Fatalf("a probe without a token must not add an attachment: %+v", c.Attachments)
	}
	if duplicate, handled := c.ChipKey(h, Quick, tea.KeyMsg{Type: tea.KeyCtrlV}); !handled || duplicate != nil {
		t.Fatalf("a second ctrl+v while probing should be ignored: handled=%v cmd=%v", handled, duplicate)
	}

	textCmd := c.AcceptImage(h, PasteImageMsg{Target: Quick, Gen: c.Gen, ID: 0, NoImage: true}, true)
	if textCmd == nil {
		t.Fatal("NoImage probe should start the text fallback")
	}
	if !c.Pasting() || c.pendingProbes != 1 {
		t.Fatalf("text fallback started with pending=%d Pasting=%v, want pending through delivery", c.pendingProbes, c.Pasting())
	}
	textMsg, ok := textCmd().(PasteTextMsg)
	if !ok {
		t.Fatalf("fallback command returned %T, want PasteTextMsg", textCmd())
	}
	c.AcceptTextOn(h, textMsg, true)
	if c.Pasting() || c.pendingProbes != 0 {
		t.Fatalf("delivered text fallback left pending=%d Pasting=%v", c.pendingProbes, c.Pasting())
	}
	if got := c.Input.Value(); got != nearFull+"hello" {
		t.Fatalf("value = %q, want near-full plus clipboard text", got)
	}
	if len(h.errs) != 0 {
		t.Fatalf("unexpected errors: %v", h.errs)
	}
}

func TestComposerTextFallbackKeepsPastingUntilOutcome(t *testing.T) {
	nearFull := strings.Repeat("a", DefaultCharLimit-11)
	startTextFallback := func(t *testing.T, c *Composer, h *fakeHost) {
		t.Helper()
		c.Gen = 5
		startFullProbe(t, c, h)
		if cmd := c.AcceptImage(h, PasteImageMsg{Target: Quick, Gen: 5, ID: 0, NoImage: true}, true); cmd == nil {
			t.Fatal("NoImage probe should start text fallback")
		}
		if !c.Pasting() || c.pendingProbes != 1 {
			t.Fatalf("pending=%d Pasting=%v, want pending through text fallback", c.pendingProbes, c.Pasting())
		}
	}

	t.Run("success clears pending", func(t *testing.T) {
		h := &fakeHost{}
		c := newComposer(nearFull)
		startTextFallback(t, c, h)
		c.AcceptTextOn(h, PasteTextMsg{
			Target: Quick,
			Gen:    5,
			Inner:  tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("ok"), Paste: true},
		}, true)
		if c.Pasting() || c.pendingProbes != 0 {
			t.Fatalf("success left pending=%d Pasting=%v", c.pendingProbes, c.Pasting())
		}
		if c.Input.Value() != nearFull+"ok" {
			t.Fatalf("value = %q", c.Input.Value())
		}
	})

	t.Run("read error clears pending", func(t *testing.T) {
		h := &fakeHost{}
		c := newComposer(nearFull)
		startTextFallback(t, c, h)
		c.AcceptTextOn(h, PasteTextMsg{Target: Quick, Gen: 5, Inner: os.ErrPermission}, true)
		if c.Pasting() || c.pendingProbes != 0 {
			t.Fatalf("error left pending=%d Pasting=%v", c.pendingProbes, c.Pasting())
		}
		if len(h.errs) != 1 || !strings.Contains(h.errs[0], "permission") {
			t.Fatalf("errors = %v, want permission error", h.errs)
		}
	})

	t.Run("limit refusal clears pending", func(t *testing.T) {
		h := &fakeHost{}
		c := newComposer(strings.Repeat("a", DefaultCharLimit))
		c.Gen = 5
		startFullProbe(t, c, h)
		if cmd := c.AcceptImage(h, PasteImageMsg{Target: Quick, Gen: 5, ID: 0, NoImage: true}, true); cmd == nil {
			t.Fatal("NoImage probe should start text fallback")
		}
		c.AcceptTextOn(h, PasteTextMsg{
			Target: Quick,
			Gen:    5,
			Inner:  tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x"), Paste: true},
		}, true)
		if c.Pasting() || c.pendingProbes != 0 {
			t.Fatalf("refusal left pending=%d Pasting=%v", c.pendingProbes, c.Pasting())
		}
		if len(h.errs) != 1 || !strings.Contains(h.errs[0], "limit reached") {
			t.Fatalf("errors = %v, want limit reached", h.errs)
		}
		if len([]rune(c.Input.Value())) != DefaultCharLimit {
			t.Fatal("refusal changed the full prompt")
		}
	})

	t.Run("closed box clears pending", func(t *testing.T) {
		h := &fakeHost{}
		c := newComposer(nearFull)
		startTextFallback(t, c, h)
		c.AcceptTextOn(h, PasteTextMsg{
			Target: Quick,
			Gen:    5,
			Inner:  tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("late"), Paste: true},
		}, false)
		if c.Pasting() || c.pendingProbes != 0 {
			t.Fatalf("closed delivery left pending=%d Pasting=%v", c.pendingProbes, c.Pasting())
		}
		if c.Input.Value() != nearFull || len(h.errs) != 0 {
			t.Fatalf("closed delivery changed draft or reported: value=%q errs=%v", c.Input.Value(), h.errs)
		}
	})

	t.Run("truncation message survives pre-clear", func(t *testing.T) {
		h := &fakeHost{}
		c := newComposer(strings.Repeat("a", DefaultCharLimit-2))
		c.Gen = 5
		startFullProbe(t, c, h)
		if cmd := c.AcceptImage(h, PasteImageMsg{Target: Quick, Gen: 5, ID: 0, NoImage: true}, true); cmd == nil {
			t.Fatal("NoImage probe should start text fallback")
		}
		c.AcceptTextOn(h, PasteTextMsg{
			Target: Quick,
			Gen:    5,
			Inner:  tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("zzzz"), Paste: true},
		}, true)
		if h.cleared != 1 {
			t.Fatalf("cleared = %d, want the stale error cleared before applyLimit", h.cleared)
		}
		if len(h.errs) != 1 || !strings.Contains(h.errs[0], "truncated") {
			t.Fatalf("errors = %v, want the truncation warning to remain after the clear", h.errs)
		}
		if len([]rune(c.Input.Value())) != DefaultCharLimit {
			t.Fatalf("value runes = %d, want %d", len([]rune(c.Input.Value())), DefaultCharLimit)
		}
	})
}

func TestComposerProbeReplyClearsPastingAcrossAllOutcomes(t *testing.T) {
	nearFull := strings.Repeat("a", DefaultCharLimit-11)
	t.Run("image rejected at limit", func(t *testing.T) {
		h := &fakeHost{}
		c := newComposer(nearFull)
		c.Gen = 5
		startFullProbe(t, c, h)
		shot := tempImage(t, "probe-rejected.png")
		if cmd := c.AcceptImage(h, PasteImageMsg{Target: Quick, Gen: 5, ID: 0, Path: shot}, true); cmd != nil {
			t.Fatalf("rejected image probe returned %v", cmd)
		}
		if c.Pasting() || c.pendingProbes != 0 {
			t.Fatalf("rejected probe left pending=%d Pasting=%v", c.pendingProbes, c.Pasting())
		}
		if len(h.errs) != 1 || !strings.Contains(h.errs[0], "prompt is full") {
			t.Fatalf("errors = %v, want prompt is full", h.errs)
		}
		if !fileGone(shot) {
			t.Fatal("rejected probe left its temp file")
		}
		if c.Input.Value() != nearFull {
			t.Fatal("rejected probe changed the prompt")
		}
	})

	t.Run("read error", func(t *testing.T) {
		h := &fakeHost{}
		c := newComposer(nearFull)
		c.Gen = 5
		startFullProbe(t, c, h)
		shot := tempImage(t, "probe-error.png")
		c.AcceptImage(h, PasteImageMsg{Target: Quick, Gen: 5, ID: 0, Path: shot, Err: os.ErrPermission}, true)
		if c.Pasting() || c.pendingProbes != 0 {
			t.Fatalf("errored probe left pending=%d Pasting=%v", c.pendingProbes, c.Pasting())
		}
		if len(h.errs) != 1 || !strings.Contains(h.errs[0], "permission") {
			t.Fatalf("errors = %v, want permission error", h.errs)
		}
		if !fileGone(shot) {
			t.Fatal("errored probe left its temp file")
		}
	})

	t.Run("box closed before reply", func(t *testing.T) {
		h := &fakeHost{}
		c := newComposer(nearFull)
		c.Gen = 5
		startFullProbe(t, c, h)
		shot := tempImage(t, "probe-closed.png")
		if cmd := c.AcceptImage(h, PasteImageMsg{Target: Quick, Gen: 5, ID: 0, Path: shot}, false); cmd != nil {
			t.Fatalf("closed box probe returned %v", cmd)
		}
		if c.Pasting() || c.pendingProbes != 0 {
			t.Fatalf("closed probe left pending=%d Pasting=%v", c.pendingProbes, c.Pasting())
		}
		if len(h.errs) != 0 {
			t.Fatalf("closed box should stay silent, got %v", h.errs)
		}
		if !fileGone(shot) {
			t.Fatal("closed box probe left its temp file")
		}
	})

	t.Run("no matching pending probe is ignored", func(t *testing.T) {
		h := &fakeHost{}
		c := newComposer(nearFull)
		c.Gen = 5
		shot := tempImage(t, "probe-nopending.png")
		if cmd := c.AcceptImage(h, PasteImageMsg{Target: Quick, Gen: 5, ID: 0, Path: shot}, true); cmd != nil {
			t.Fatalf("reply without a pending probe returned %v", cmd)
		}
		if c.Pasting() || c.pendingProbes != 0 || len(h.errs) != 0 {
			t.Fatalf("reply without pending changed state: pending=%d Pasting=%v errs=%v", c.pendingProbes, c.Pasting(), h.errs)
		}
		if !fileGone(shot) {
			t.Fatal("reply without pending left its temp file")
		}
	})
}

func TestComposerStaleProbeReplyKeepsNewProbePasting(t *testing.T) {
	h := &fakeHost{}
	c := newComposer(strings.Repeat("a", DefaultCharLimit-11))
	c.Gen = 5
	startFullProbe(t, c, h)
	if !c.Pasting() {
		t.Fatal("probe should be pending")
	}
	staleShot := tempImage(t, "probe-stale.png")
	if cmd := c.AcceptImage(h, PasteImageMsg{Target: Quick, Gen: 4, ID: 0, Path: staleShot}, true); cmd != nil {
		t.Fatalf("stale probe returned %v", cmd)
	}
	if !fileGone(staleShot) {
		t.Fatal("stale probe left its temp file")
	}
	if !c.Pasting() || c.pendingProbes != 1 {
		t.Fatalf("stale reply changed new probe pending=%d Pasting=%v", c.pendingProbes, c.Pasting())
	}
	if cmd := c.AcceptImage(h, PasteImageMsg{Target: Quick, Gen: 4, ID: 0, NoImage: true}, true); cmd != nil {
		t.Fatalf("stale NoImage probe started text fallback: %v", cmd)
	}
	if !c.Pasting() || c.pendingProbes != 1 || len(h.errs) != 0 {
		t.Fatalf("stale NoImage changed state: pending=%d Pasting=%v errs=%v", c.pendingProbes, c.Pasting(), h.errs)
	}
	if cmd := c.AcceptImage(h, PasteImageMsg{Target: Quick, Gen: 5, ID: 0, NoImage: true}, true); cmd == nil {
		t.Fatal("matching NoImage reply should start text fallback")
	}
	if !c.Pasting() || c.pendingProbes != 1 {
		t.Fatalf("matching NoImage left pending=%d Pasting=%v, want pending until text delivery", c.pendingProbes, c.Pasting())
	}
	c.AcceptTextOn(h, PasteTextMsg{
		Target: Quick,
		Gen:    5,
		Inner:  tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x"), Paste: true},
	}, true)
	if c.Pasting() || c.pendingProbes != 0 {
		t.Fatalf("matching text delivery left pending=%d Pasting=%v", c.pendingProbes, c.Pasting())
	}
}

func TestComposerResetClearsPendingProbeAndFencedReplyStaysOut(t *testing.T) {
	h := &fakeHost{}
	nearFull := strings.Repeat("a", DefaultCharLimit-11)
	c := newComposer(nearFull)
	c.Gen = 5
	startFullProbe(t, c, h)
	if !c.Pasting() {
		t.Fatal("probe should be pending")
	}
	if !c.Reset() {
		t.Fatal("Reset should report the pending probe")
	}
	if c.pendingProbes != 0 || c.Pasting() || c.Input.Value() != "" {
		t.Fatalf("Reset left pending=%d Pasting=%v value=%q", c.pendingProbes, c.Pasting(), c.Input.Value())
	}

	// The root advances Gen on an accepted draft with a pending probe.
	c.Gen = 7
	c.Input.SetValue(nearFull)
	c.Input.CursorEnd()
	startFullProbe(t, c, h)
	if !c.Pasting() {
		t.Fatal("new probe should be pending")
	}
	oldShot := tempImage(t, "probe-fenced.png")
	if cmd := c.AcceptImage(h, PasteImageMsg{Target: Quick, Gen: 5, ID: 0, Path: oldShot}, true); cmd != nil {
		t.Fatalf("fenced probe returned %v", cmd)
	}
	if !fileGone(oldShot) {
		t.Fatal("fenced probe left its temp file")
	}
	if !c.Pasting() || c.pendingProbes != 1 || c.Input.Value() != nearFull {
		t.Fatalf("fenced reply disturbed new draft: pending=%d Pasting=%v value=%q", c.pendingProbes, c.Pasting(), c.Input.Value())
	}
	if cmd := c.AcceptImage(h, PasteImageMsg{Target: Quick, Gen: 5, ID: 0, NoImage: true}, true); cmd != nil {
		t.Fatalf("fenced NoImage probe started text fallback: %v", cmd)
	}
	if !c.Pasting() || c.pendingProbes != 1 || len(h.errs) != 0 {
		t.Fatalf("fenced NoImage disturbed new probe: pending=%d Pasting=%v errs=%v", c.pendingProbes, c.Pasting(), h.errs)
	}
	if cmd := c.AcceptImage(h, PasteImageMsg{Target: Quick, Gen: 7, ID: 0, NoImage: true}, true); cmd == nil {
		t.Fatal("new probe's matching reply should resolve")
	}
	if !c.Pasting() || c.pendingProbes != 1 {
		t.Fatalf("new probe's text fallback pending=%d Pasting=%v", c.pendingProbes, c.Pasting())
	}
	c.AcceptTextOn(h, PasteTextMsg{
		Target: Quick,
		Gen:    7,
		Inner:  tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x"), Paste: true},
	}, true)
	if c.Pasting() || c.pendingProbes != 0 {
		t.Fatalf("new probe delivery left pending=%d Pasting=%v", c.pendingProbes, c.Pasting())
	}
}
