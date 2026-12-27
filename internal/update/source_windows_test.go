//go:build windows

package update

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

// TestPrintManagerHelper is the process TestDetectWingetManagerStartedThroughAlias
// starts through the alias.
func TestPrintManagerHelper(t *testing.T) {
	if os.Getenv("AGENT_MANAGER_PRINT_MANAGER") != "1" {
		return
	}
	self, err := os.Executable()
	testenv.Must(t, err)
	fmt.Printf("started from %s, managed by %q\n", self, DetectManager(self).Name)
}

// The alias is all that marks an install made with --location, so the running
// binary has to see the alias it was started through and not its target.
func TestDetectWingetManagerStartedThroughAlias(t *testing.T) {
	self, err := os.Executable()
	testenv.Must(t, err)
	binary, err := os.ReadFile(self)
	testenv.Must(t, err)
	dir := t.TempDir()
	target := filepath.Join(dir, "Tools", binaryName)
	alias := filepath.Join(dir, "WinGet", "Links", binaryName)
	testenv.Must(t, os.MkdirAll(filepath.Dir(target), 0o755))
	testenv.Must(t, os.MkdirAll(filepath.Dir(alias), 0o755))
	testenv.Must(t, os.WriteFile(target, binary, 0o755))
	testenv.Must(t, os.Symlink(target, alias))

	started := exec.Command(alias, "-test.run=^TestPrintManagerHelper$")
	started.Env = append(os.Environ(), "AGENT_MANAGER_PRINT_MANAGER=1")
	output, err := started.CombinedOutput()
	if err != nil || !strings.Contains(string(output), `managed by "winget"`) {
		t.Fatalf("started through the alias: %v\n%s", err, output)
	}
}
