//go:build unix

package terminal

import (
	"errors"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

// A child of the manager that exits stays in the process table as a zombie
// until it is waited on. signal 0 still finds a zombie, and returns ESRCH
// only once the child has been reaped.
func TestStartReapedReapsTheExitedChild(t *testing.T) {
	cmd := exec.Command("true")
	if err := StartReaped(cmd); err != nil {
		t.Fatalf("StartReaped: %v", err)
	}
	pid := cmd.Process.Pid
	var err error
	if !testenv.WaitFor(5*time.Second, func() bool {
		err = syscall.Kill(pid, 0)
		return errors.Is(err, syscall.ESRCH)
	}) {
		t.Fatalf("pid %d still in the process table 5s after exiting (signal 0: %v): the child was never reaped", pid, err)
	}
}

func TestStartReapedReturnsTheStartError(t *testing.T) {
	if err := StartReaped(exec.Command("/nonexistent/agent-manager-test-binary")); err == nil {
		t.Fatal("StartReaped of a missing binary returned nil")
	}
}
