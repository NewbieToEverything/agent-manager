//go:build unix

package install

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

// A ctrl+c in the install tab signals the whole process group, which kills
// the script before its last line: the trap is what still tells the
// manager the install ended, so a pending install cannot outlive it.
func TestInstallScriptReportsAnInterrupt(t *testing.T) {
	dir := t.TempDir()
	statusFile := filepath.Join(dir, "status")
	script := filepath.Join(dir, "install.sh")
	testenv.Must(t, os.WriteFile(script, []byte(Script("sleep 3", statusFile)), 0o755))
	command := exec.Command("sh", script)
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	out, err := command.StdoutPipe()
	testenv.Must(t, err)
	testenv.Must(t, command.Start())
	t.Cleanup(func() { _ = command.Process.Kill() })

	// The script echoes the command it is about to run, which the shell
	// reaches only once the trap is armed.
	if _, err := bufio.NewReader(out).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	testenv.Must(t, syscall.Kill(-command.Process.Pid, syscall.SIGINT))
	_ = command.Wait()

	var status []byte
	if !testenv.WaitFor(5*time.Second, func() bool {
		status, err = os.ReadFile(statusFile)
		return err == nil
	}) {
		t.Fatal("an interrupted install never wrote its status")
	}
	if string(status) != "130" {
		t.Fatalf("status = %q, want the interrupt reported as 130", status)
	}
}
