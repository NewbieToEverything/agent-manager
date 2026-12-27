//go:build windows

package catalog

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

// A manager killed outright never reaches StopAll; the job it held closes
// with it and ends the server and the child the server started.
func TestAManagerThatDiesTakesItsCatalogServersWithIt(t *testing.T) {
	dir := t.TempDir()
	serverFile, childFile := filepath.Join(dir, "server.pid"), filepath.Join(dir, "child.pid")
	host := exec.Command(os.Args[0])
	host.Env = append(os.Environ(), "CATALOG_FAKE=catalog-host", "CATALOG_SERVER_PID="+serverFile, "CATALOG_CHILD_PID="+childFile)
	testenv.Must(t, host.Start())
	server, child := waitPid(t, serverFile), waitPid(t, childFile)
	testenv.Must(t, host.Process.Kill())
	_ = host.Wait()
	if !testenv.WaitFor(2*time.Second, func() bool { return !testenv.ProcessAlive(server) && !testenv.ProcessAlive(child) }) {
		t.Fatalf("server %d alive %v, child %d alive %v after the manager died", server, testenv.ProcessAlive(server), child, testenv.ProcessAlive(child))
	}
}
