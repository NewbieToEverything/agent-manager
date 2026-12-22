package presentation

import (
	"strings"
	"testing"
	"unsafe"
)

// A line every frame asks for stays; one no frame asks for is gone within
// two generations, so a pane that streams for a day does not grow the memo.
func TestLineMemoKeepsWhatIsReadAndDropsTheRest(t *testing.T) {
	var memo LineMemo[int]
	memo.Put(-1, "read every turn")
	memo.Put(-2, "never read again")
	for i := range 4 * lineMemoGeneration {
		memo.Put(i, "passing")
		if i%(lineMemoGeneration/2) == 0 {
			if line, kept := memo.Get(-1); !kept || line != "read every turn" {
				t.Fatalf("after %d puts the line read every turn is gone", i)
			}
		}
	}
	if _, kept := memo.Get(-2); kept {
		t.Fatal("a line nothing read survived four generations")
	}
	if held := len(memo.young) + len(memo.old); held > 2*lineMemoGeneration {
		t.Fatalf("memo holds %d lines, two generations are %d", held, 2*lineMemoGeneration)
	}
}

func TestLineMemoAnswersWithWhatWasPut(t *testing.T) {
	var memo LineMemo[string]
	if _, kept := memo.Get("absent"); kept {
		t.Fatal("an empty memo answered")
	}
	memo.Put("row", "first")
	memo.Put("row", "second")
	if line, kept := memo.Get("row"); !kept || line != "second" {
		t.Fatalf("Get = %q, %t; want the line put last", line, kept)
	}
}

// A row is a slice of the capture it was cut from. The memo outlives the
// capture by hundreds of frames, so it has to hold copies: a kept slice
// would keep the whole capture, once for every frame a kept row came from.
func TestLineMemoKeepsCopiesNotTheCaptureARowWasCutFrom(t *testing.T) {
	within := func(part, whole string) bool {
		if part == "" {
			return false
		}
		at := uintptr(unsafe.Pointer(unsafe.StringData(part)))
		start := uintptr(unsafe.Pointer(unsafe.StringData(whole)))
		return at >= start && at < start+uintptr(len(whole))
	}
	capture := strings.Repeat("a row of a capture\n", 400)
	row := capture[19:37]
	memo := LineMemo[string]{Own: strings.Clone}
	memo.Put(row, row)
	if line, kept := memo.Get(row); !kept || line != row {
		t.Fatalf("Get = %q, %t; want the row back", line, kept)
	}
	// Push the row into the old generation, then read it through a row cut
	// from a later capture: it moves back under the key the memo owns.
	for i := range lineMemoGeneration {
		memo.Put(strings.Repeat("x", i+1), "filler")
	}
	later := strings.Repeat("a row of a capture\n", 400)
	if _, kept := memo.Get(later[19:37]); !kept {
		t.Fatal("the row was dropped after one generation")
	}
	for _, generation := range []map[string]keptLine[string]{memo.young, memo.old} {
		for key, kept := range generation {
			for _, held := range []string{key, kept.key, kept.line} {
				if within(held, capture) || within(held, later) {
					t.Fatalf("the memo holds %q as a slice of a capture", held)
				}
			}
		}
	}
}
