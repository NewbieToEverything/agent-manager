package tmux

import (
	"os/exec"
	"syscall"
)

// endWithManager has the kernel end a waiting client if the manager dies
// without closing it. Without this a manager that is killed leaves the
// client it had waiting asleep on the server until the server exits. The
// signal follows the thread that started the client, which Go may in rare
// cases retire first; a read that finds its client ended falls back to a
// plain capture.
func endWithManager(cmd *exec.Cmd) {
	cmd.SysProcAttr.Pdeathsig = syscall.SIGKILL
}
