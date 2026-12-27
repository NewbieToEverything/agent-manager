package apply

import (
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/agentsession"
	"github.com/YoanWai/agent-manager/internal/config"
)

// A fork still in use keeps writing its log, so its mtime says nothing about
// when it was made.
func TestNewForkSkipsAnEarlierForkStillInUse(t *testing.T) {
	forked := time.Now()
	forks := []string{"busy-fork"}
	tool := config.CLI{Adapter: config.Adapter{Forks: func(_ agentsession.Launch, sourceID string, since time.Time) ([]string, error) {
		if sourceID != "source" || !since.Equal(forked.Add(-agentsession.ClockSlack)) {
			t.Errorf("listed the forks of %s since %v", sourceID, since)
		}
		return forks, nil
	}}}
	earlier := []string{"busy-fork"}
	if id, ok := newFork(tool, agentsession.Launch{}, "source", forked, earlier); ok {
		t.Fatalf("newFork = %q; want the busy fork skipped", id)
	}
	forks = append(forks, "new-fork")
	if id, ok := newFork(tool, agentsession.Launch{}, "source", forked, earlier); !ok || id != "new-fork" {
		t.Fatalf("newFork = %q, %v; want new-fork", id, ok)
	}
}
