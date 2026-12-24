package execution

import (
	"testing"

	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/store"
)

func TestUnseenTurnTracksCodex0179FinalReply(t *testing.T) {
	cfg, err := config.Default()
	if err != nil {
		t.Fatal(err)
	}
	engine, err := status.NewEngine(cfg)
	if err != nil {
		t.Fatal(err)
	}
	poller := &Runner{engine: engine, turnMarks: map[string]turnMark{}}
	sess := store.Session{ID: "sess-1", Tool: "codex", Status: status.Idle}
	frame := func(reply string) string {
		return "› run checks\n• Ran make test\n▸ Worked for 39s • 13:55\n• " + reply + "\n" +
			"────────────────────────────────────────────────────────────────────────────────\n" +
			"› Ask Codex to do anything\n" +
			"────────────────────────────────────────────────────────────────────────────────\n" +
			"  GPT-6-Luna low · /workspace/demo\n  codex-demo · ready"
	}
	first := map[string]turnMark{}
	if poller.unseenTurn(sess, frame("All checks passed."), 80, status.Idle, first) {
		t.Fatal("first poll cannot be an unseen turn")
	}
	poller.turnMarks = first
	second := map[string]turnMark{}
	if !poller.unseenTurn(sess, frame("One check failed."), 80, status.Idle, second) {
		t.Fatal("changed final reply should be an unseen turn")
	}
}
