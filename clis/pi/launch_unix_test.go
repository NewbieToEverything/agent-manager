//go:build !windows

package pi

import (
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
)

func TestPiLoadsAnExtensionBesideTheUsers(t *testing.T) {
	clitest.WantExtension(t, addExtension, "agent-manager-pi.ts", `["session_start"]`, `...["--tool","acme","--spawned"]`)
}
