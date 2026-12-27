//go:build unix

package inputguard

import (
	"bytes"
	"fmt"

	"github.com/YoanWai/agent-manager/internal/systheme"
)

var paletteHead = []byte("\x1b]4;")
var backgroundHead = []byte("\x1b]11;")

// colorState stores only a confirmed OSC 4/11 body, never ordinary input.
type colorState struct {
	kind    ColorKind
	index   int
	digits  int
	rgb     int
	channel int
	body    [14]byte
	length  int
	sawESC  bool
}

// shortColorHead distinguishes an unfinished introducer from other escapes.
func shortColorHead(b []byte) bool {
	return len(b) < len(paletteHead) && bytes.HasPrefix(paletteHead, b) ||
		len(b) < len(backgroundHead) && bytes.HasPrefix(backgroundHead, b)
}

// consume returns whether c belonged to the reply. On invalid input the
// caller reprocesses c as normal input. A failed ST also restores its ESC
// unless c is Ctrl+C.
func (s *colorState) consume(c byte, emit func(ColorReply)) bool {
	if s.sawESC {
		if c == '\\' {
			s.finish(emit)
			return true
		}
		*s = colorState{}
		return false
	}
	if s.rgb == 5 && s.channel == 2 && s.digits > 0 {
		switch c {
		case '\a':
			s.finish(emit)
			return true
		case esc:
			s.sawESC = true
			return true
		}
	}
	if c == esc {
		// Even a truncated body can be followed by an ST.
		s.sawESC = true
		return true
	}
	if s.kind == ColorPalette && s.rgb == 0 {
		if c >= '0' && c <= '9' && s.digits < 3 {
			s.index = s.index*10 + int(c-'0')
			s.digits++
			return true
		}
		if c == ';' && s.digits > 0 {
			s.rgb = 1
			s.digits = 0
			return true
		}
	} else {
		// rgb is 1..4 while reading "rgb:", then 5 in the channels.
		if s.rgb == 0 {
			s.rgb = 1
		}
		if s.rgb <= 4 {
			if c == "rgb:"[s.rgb-1] {
				s.rgb++
				return true
			}
		} else if c == '/' && s.digits > 0 && s.channel < 2 {
			s.body[s.length] = c
			s.length++
			s.channel++
			s.digits = 0
			return true
		} else if isHex(c) && s.digits < 4 {
			s.body[s.length] = c
			s.length++
			s.digits++
			return true
		}
	}
	*s = colorState{}
	return false
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func (s *colorState) finish(emit func(ColorReply)) {
	defer func() { *s = colorState{} }()
	if s.rgb != 5 || s.channel != 2 || s.digits == 0 || s.index >= 16 {
		return
	}
	r, g, b, ok := systheme.ParseRGB("rgb:" + string(s.body[:s.length]))
	if ok {
		emit(ColorReply{Kind: s.kind, Index: s.index, Hex: fmt.Sprintf("#%02x%02x%02x", r, g, b), R: r, G: g, B: b})
	}
}

// scan strips confirmed colors and produces only complete ordinary messages.
func (g *Guard) scan(out []byte, keepShort bool) []byte {
	for len(g.pending) > 0 {
		if len(out) == cap(out) {
			return out
		}
		b := g.pending
		// A held startup key must not become part of a ready-mode shortcut.
		// Keep its prefix only if it can still identify a color reply.
		if g.heldSamplingHead > 0 {
			switch {
			case bytes.HasPrefix(b, paletteHead), bytes.HasPrefix(b, backgroundHead):
				g.heldSamplingHead = 0
			case keepShort && shortColorHead(b):
				return out
			case g.sampling.Load():
				g.heldSamplingHead = 0
			default:
				g.pending = b[g.heldSamplingHead:]
				g.heldSamplingHead = 0
				continue
			}
		}
		if g.color.kind != 0 {
			restoreESC := g.color.sawESC && b[0] != 3
			if g.color.consume(b[0], g.emitColor) {
				g.pending = b[1:]
			} else if restoreESC {
				// The ESC was a possible ST, but now belongs to ordinary
				// input (or the introducer of another color reply).
				g.pending = append([]byte{esc}, b...)
			}
			continue
		}
		if b[0] == esc {
			switch {
			case bytes.HasPrefix(b, paletteHead):
				g.color.kind = ColorPalette
				g.pending = b[len(paletteHead):]
				continue
			case bytes.HasPrefix(b, backgroundHead):
				g.color.kind = ColorBackground
				g.pending = b[len(backgroundHead):]
				continue
			case shortColorHead(b) && keepShort:
				return out
			case g.sampling.Load() && len(b) >= 2 && b[1] == 3:
				g.pending = b[1:]
				continue
			}
			end := escapeEnd(b, 0)
			if end < 0 {
				return out
			}
			end = min(end, cap(out)-len(out))
			out = append(out, b[:end]...)
			g.pending = b[end:]
			continue
		}
		n := completeLen(b)
		// Stop at the next escape so its OSC prefix is recognized.
		if i := bytes.IndexByte(b, esc); i >= 0 && i < n {
			n = i
		}
		if n == 0 {
			return out
		}
		n = min(n, cap(out)-len(out))
		out = append(out, b[:n]...)
		g.pending = b[n:]
	}
	return out
}

func (g *Guard) emitColor(reply ColorReply) {
	select {
	case g.replies <- reply:
	default:
	}
}
