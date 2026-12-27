package codex

import (
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestPrepareKeepsCodexOffTheSharedServer(t *testing.T) {
	command, err := clitest.Load(t, CLI).Prepare("codex resume abc")
	testenv.Must(t, err)
	if command != "codex resume abc --no-daemon" {
		t.Fatalf("codex command = %q, want every launch line to run its own server", command)
	}
}
