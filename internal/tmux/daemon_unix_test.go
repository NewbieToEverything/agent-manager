//go:build !windows

package tmux

import (
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestProcessArgsReadsTheArgumentsApart(t *testing.T) {
	if got, alive := processArgs(os.Getpid()); !alive || !slices.Equal(got, os.Args) {
		t.Fatalf("processArgs(self) = %q, %v; want %q, alive", got, alive, os.Args)
	}
}

// Claude Code's daemon can exit between the listing and the walk, and the
// walk ends there, whether or not the process was reaped yet.
func TestProcessArgsReportsAnExitedProcess(t *testing.T) {
	cmd := exec.Command("true")
	testenv.Must(t, cmd.Start())
	pid := strconv.Itoa(cmd.Process.Pid)
	var state []byte
	if !testenv.WaitFor(5*time.Second, func() bool {
		state, _ = exec.Command("ps", "-o", "stat=", "-p", pid).Output()
		return strings.HasPrefix(strings.TrimSpace(string(state)), "Z")
	}) {
		t.Fatalf("true never became a zombie: state %q", state)
	}
	if _, alive := processArgs(cmd.Process.Pid); alive {
		t.Fatal("processArgs(unreaped) is alive, want exited")
	}
	testenv.Must(t, cmd.Wait())
	if _, alive := processArgs(cmd.Process.Pid); alive {
		t.Fatal("processArgs(reaped) is alive, want exited")
	}
}

// Another user's process, such as a sudo above the caller, still runs even
// when its arguments are out of reach, so the walk goes on past it.
func TestProcessArgsKeepsAnotherUsersProcessAlive(t *testing.T) {
	if _, alive := processArgs(1); !alive {
		t.Fatal("processArgs(1) is not alive")
	}
}
