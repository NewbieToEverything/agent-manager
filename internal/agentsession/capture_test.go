package agentsession

import (
	"testing"
	"time"
)

func lone(id string) Listing {
	return func(Query) ([]Candidate, error) { return []Candidate{{ID: id, ModTime: time.Now()}}, nil }
}

// Recapture returns the conversation a resumed session picked, and only
// when exactly one store entry answers the relaunch: a resumed session
// replays an existing conversation rather than minting one, so a shared cwd
// can hold several touched entries and none of them may be guessed from.

func TestRecaptureRefusesWithoutSnapshot(t *testing.T) {
	store := lone("some-uuid")
	// A nil snapshot means the relaunch predates snapshot capture; recapture
	// must refuse rather than guess from a bare cutoff.
	if id, ok := Recapture(store, Launch{Cwd: "/repo"}, nil, map[string]bool{}); ok {
		t.Fatalf("expected no match without a snapshot, got %q", id)
	}
}

// An empty store is a real pre-launch state, not a failure: any conversation
// that appears after it qualifies.
func TestRecaptureBindsAfterAnEmptySnapshot(t *testing.T) {
	snapshot := map[string]int64{}
	store := lone("fresh-uuid")

	id, ok := Recapture(store, Launch{Cwd: "/repo"}, snapshot, map[string]bool{})
	if !ok || id != "fresh-uuid" {
		t.Fatalf("got id=%q ok=%v, want fresh-uuid true", id, ok)
	}
}
