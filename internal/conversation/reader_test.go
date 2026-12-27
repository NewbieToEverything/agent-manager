package conversation

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestHeldConversationOfAProcessThatIsGone(t *testing.T) {
	gone := exec.Command("true")
	testenv.Must(t, gone.Run())
	if id, err := Held(Agent{PID: gone.Process.Pid}, filepath.Base); err != nil || id != "" {
		t.Fatalf("gone process = %q, %v; want nothing", id, err)
	}
}

// A pid recorded before this process started belonged to an agent that has
// since quit, so what this process holds is not that agent's conversation.
func TestHeldConversationOfAPIDReusedSinceTheRecord(t *testing.T) {
	file, err := os.Create(filepath.Join(t.TempDir(), "01a1183b-cbc5.json"))
	testenv.Must(t, err)
	defer file.Close()
	conversationOf := func(path string) string {
		if filepath.Base(path) == "01a1183b-cbc5.json" {
			return "01a1183b-cbc5"
		}
		return ""
	}
	reused := Agent{PID: os.Getpid(), Recorded: time.Now().Add(-time.Hour)}
	if id, err := Held(reused, conversationOf); err != nil || id != "" {
		t.Fatalf("reused pid = %q, %v; want nothing", id, err)
	}
}
