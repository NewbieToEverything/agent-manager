//go:build unix

package inputguard

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func colorBurst() string {
	var b strings.Builder
	for i := 0; i < 16; i++ {
		fmt.Fprintf(&b, "\x1b]4;%d;rgb:abc/def/123\x1b\\", i)
	}
	return b.String()
}

func colorRead(t *testing.T, g *Guard, w interface{ WriteString(string) (int, error) }, s string) string {
	t.Helper()
	if _, err := w.WriteString(s); err != nil {
		t.Fatal(err)
	}
	p := make([]byte, 256)
	n, err := g.Read(p)
	if err != nil {
		t.Fatal(err)
	}
	if n > len(p) {
		t.Fatalf("read %d exceeds buffer", n)
	}
	return string(p[:n])
}

func oneReply(t *testing.T, g *Guard) ColorReply {
	t.Helper()
	select {
	case reply := <-g.Replies():
		return reply
	default:
		t.Fatal("missing color reply")
		return ColorReply{}
	}
}

type recordedColorReads struct {
	io.Reader
	sizes []int
}

func (r *recordedColorReads) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.sizes = append(r.sizes, n)
	return n, err
}

func TestColorBurstAcrossReadBudget(t *testing.T) {
	g, w := guardFor(t)
	reads := &recordedColorReads{Reader: g.reader}
	g.reader = reads
	burst := colorBurst()
	if len(burst) != 374 {
		t.Fatalf("burst length = %d, want 374", len(burst))
	}
	if got := colorRead(t, g, w, burst); got != "" {
		t.Fatalf("leaked %q", got)
	}
	if !slices.Equal(reads.sizes, []int{256, 118}) {
		t.Fatalf("wire read sizes %v, want [256 118]", reads.sizes)
	}
	t.Logf("wire read sizes %v; returned 0 ordinary bytes", reads.sizes)
	for i := 0; i < 16; i++ {
		if r := oneReply(t, g); r.Kind != ColorPalette || r.Index != i || r.Hex != "#abde12" {
			t.Fatalf("reply %d: %+v", i, r)
		}
	}
}

func TestColorAllSplits(t *testing.T) {
	for _, frame := range []string{"\x1b]4;1;rgb:1/2/3\a", "\x1b]4;1;rgb:1/2/3\x1b\\", "\x1b]11;rgb:1/2/3\a", "\x1b]11;rgb:1/2/3\x1b\\"} {
		for cut := 1; cut < len(frame); cut++ {
			t.Run(fmt.Sprintf("%q/%d", frame, cut), func(t *testing.T) {
				g, w := guardFor(t)
				g.SetSamplingMode(true)
				g.readable = func() bool { return false }
				if got := colorRead(t, g, w, frame[:cut]); got != "" {
					t.Fatalf("first read leaked %q", got)
				}
				if got := colorRead(t, g, w, frame[cut:]+"z"); got != "z" {
					t.Fatalf("second read = %q", got)
				}
				if r := oneReply(t, g); r.Hex != "#112233" {
					t.Fatalf("reply %+v", r)
				}
			})
		}
	}
}

func TestColorInvalidRecoveryIndependentOfRead(t *testing.T) {
	for _, input := range []struct{ head, tail, want string }{
		{"\x1b]11;rgb:1111/22", "nr\a", "nr\a"},
		{"\x1b]11;rgb:1/2/3", "x\a", "x\a"},
		{"\x1b]11;rgb:2/", "\x1b\x03", "\x03"},
	} {
		for _, split := range []bool{false, true} {
			g, w := guardFor(t)
			g.readable = func() bool { return false }
			var got string
			if split {
				got = colorRead(t, g, w, input.head)
				for i := range input.tail {
					got += colorRead(t, g, w, input.tail[i:i+1])
				}
			} else {
				got = colorRead(t, g, w, input.head+input.tail)
			}
			if got != input.want {
				t.Fatalf("split=%v input=%q: got %q want %q", split, input.head+input.tail, got, input.want)
			}
		}
	}
}

func TestColorSamplingCtrlCAndReadyAltCtrlC(t *testing.T) {
	g, w := guardFor(t)
	g.SetSamplingMode(true)
	if got := colorRead(t, g, w, "\x1b"); got != "" {
		t.Fatalf("startup ESC = %q", got)
	}
	if got := colorRead(t, g, w, "\x03"); got != "\x03" {
		t.Fatalf("startup Ctrl+C = %q", got)
	}
	g.SetSamplingMode(false)
	for _, key := range []string{"\x1b\x03", "\x1b", "\x1b]", "\x1b]2;"} {
		start := time.Now()
		if got := colorRead(t, g, w, key); got != key {
			t.Fatalf("ready %q = %q", key, got)
		}
		if time.Since(start) > 80*time.Millisecond {
			t.Fatalf("ready key delayed: %q", key)
		}
	}
}

func TestColorResetClearsConfirmedBody(t *testing.T) {
	g, w := guardFor(t)
	if got := colorRead(t, g, w, "\x1b]11;rgb:1/2/"); got != "" {
		t.Fatalf("leaked %q", got)
	}
	ResetActive()
	if got := colorRead(t, g, w, "3\a"); got != "3\a" {
		t.Fatalf("post reset = %q", got)
	}
	select {
	case r := <-g.Replies():
		t.Fatalf("stale reply %+v", r)
	default:
	}
}

func TestColorOutOfRangeIndexIsConsumed(t *testing.T) {
	g, w := guardFor(t)
	if got := colorRead(t, g, w, "\x1b]4;255;rgb:1/2/3\az"); got != "z" {
		t.Fatalf("leaked %q", got)
	}
	select {
	case r := <-g.Replies():
		t.Fatalf("unexpected reply %+v", r)
	default:
	}
}

func TestBubbleTeaColorBurstDeliversKeysWithoutMoreInput(t *testing.T) {
	read, write := pipeInput(t)
	g := New(read)
	rec := &msgRecorder{msgs: make(chan tea.Msg, 64), started: make(chan struct{})}
	p := tea.NewProgram(rec, tea.WithInput(g), tea.WithoutRenderer())
	t.Cleanup(p.Kill)
	go func() { _, _ = p.Run() }()
	select {
	case <-rec.started:
	case <-time.After(2 * time.Second):
		t.Fatal("program not started")
	}
	if _, err := write.WriteString(colorBurst() + "z"); err != nil {
		t.Fatal(err)
	}
	timeout := time.After(2 * time.Second)
	for i := 0; i < 16; i++ {
		select {
		case r := <-g.Replies():
			if r.Index != i {
				t.Fatalf("reply %d = %+v", i, r)
			}
		case <-timeout:
			t.Fatal("missing reply")
		}
	}
	for {
		select {
		case msg := <-rec.msgs:
			if key, ok := msg.(tea.KeyMsg); ok {
				if key.String() != "z" {
					t.Fatalf("unexpected key: %+v", key)
				}
				return
			}
		case <-timeout:
			t.Fatal("normal key stranded")
		}
	}
}
