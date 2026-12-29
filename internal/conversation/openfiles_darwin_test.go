package conversation

import (
	"os/exec"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

// The kernel frees a large agent's memory for a while after a kill, and
// libproc refuses to answer for it all that time.
func TestOpenFilesOfAnAgentThatIsStillExiting(t *testing.T) {
	agent := exec.Command("/usr/bin/perl", "-e", `$memory = "a" x 150000000; $| = 1; print "ready"; sleep 60`)
	ready, err := agent.StdoutPipe()
	testenv.Must(t, err)
	testenv.Must(t, agent.Start())
	_, err = ready.Read(make([]byte, 5))
	testenv.Must(t, err)
	testenv.Must(t, agent.Process.Kill())
	for end := time.Now().Add(50 * time.Millisecond); time.Now().Before(end); {
		if _, err := openFiles(agent.Process.Pid); err != nil {
			t.Errorf("an exiting process fails the look: %v", err)
			break
		}
	}
	agent.Wait()
}
