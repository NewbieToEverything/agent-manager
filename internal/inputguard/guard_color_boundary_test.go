//go:build unix

package inputguard

import (
	"strings"
	"testing"
)

func TestColorHeadAtFullOrdinaryReadBoundary(t *testing.T) {
	g, w := guardFor(t)
	ordinary := strings.Repeat("a", 254)
	if _, err := w.WriteString(ordinary + "\x1b]4;1;rgb:abc/def/123\x1b\\z"); err != nil {
		t.Fatal(err)
	}
	p := make([]byte, 256)
	n, err := g.Read(p)
	if err != nil || string(p[:n]) != ordinary {
		t.Fatalf("first read = %q, %v; want 254 ordinary bytes", p[:n], err)
	}
	n, err = g.Read(p)
	if err != nil || string(p[:n]) != "z" {
		t.Fatalf("second read = %q, %v; want z", p[:n], err)
	}
	select {
	case got := <-g.Replies():
		if got.Kind != ColorPalette || got.Index != 1 || got.Hex != "#abde12" {
			t.Fatalf("reply = %+v", got)
		}
	default:
		t.Fatal("missing color reply")
	}
}

func TestStartupHeldEscapeDoesNotBecomeReadyShortcut(t *testing.T) {
	g, w := guardFor(t)
	p := make([]byte, 256)
	g.SetSamplingMode(true)
	if _, err := w.WriteString("\x1b"); err != nil {
		t.Fatal(err)
	}
	if n, err := g.Read(p); n != 0 || err != nil {
		t.Fatalf("startup read = %d, %v", n, err)
	}
	g.SetSamplingMode(false)
	if _, err := w.WriteString("x"); err != nil {
		t.Fatal(err)
	}
	n, err := g.Read(p)
	if err != nil || string(p[:n]) != "x" {
		t.Fatalf("ready read = %q, %v", p[:n], err)
	}
}

func TestStartupHeldHeadCanStillCompleteAfterReady(t *testing.T) {
	g, w := guardFor(t)
	p := make([]byte, 256)
	g.SetSamplingMode(true)
	if _, err := w.WriteString("\x1b]4"); err != nil {
		t.Fatal(err)
	}
	if n, err := g.Read(p); n != 0 || err != nil {
		t.Fatalf("startup read = %d, %v", n, err)
	}
	g.SetSamplingMode(false)
	if _, err := w.WriteString(";2;rgb:1/2/3\az"); err != nil {
		t.Fatal(err)
	}
	n, err := g.Read(p)
	if err != nil || string(p[:n]) != "z" {
		t.Fatalf("ready read = %q, %v", p[:n], err)
	}
	select {
	case got := <-g.Replies():
		if got.Index != 2 || got.Hex != "#112233" {
			t.Fatalf("reply = %+v", got)
		}
	default:
		t.Fatal("missing color reply")
	}
}
