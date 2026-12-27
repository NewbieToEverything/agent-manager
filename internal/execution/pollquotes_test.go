package execution

import (
	"errors"
	"testing"

	"github.com/YoanWai/agent-manager/internal/agentsession"
	"github.com/YoanWai/agent-manager/internal/store"
)

// rowLines only asks for a transcript of a CLI that keeps one, and a lookup
// that fails is not a missing file. Swallowing that error hides a record
// this package could not read.
func TestResolveTranscriptReturnsAFailedLookup(t *testing.T) {
	poller := &Runner{clis: builtinCLIs(t)}
	if poller.readsTranscript(store.Session{Tool: "cursor", AgentSessionID: "sess"}) {
		t.Fatal("cursor keeps no transcript, and the poller asks for one")
	}
	unreadable := errors.New("no home directory")
	transcript := &agentsession.Transcript{Path: func(agentsession.Launch, string) (string, error) { return "", unreadable }}
	if _, err := resolveTranscript(transcript, agentsession.Launch{}, t.TempDir(), "sess"); !errors.Is(err, unreadable) {
		t.Fatalf("err = %v, want the failed lookup", err)
	}
}
