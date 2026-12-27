//go:build !windows

package omp

import (
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
)

func TestOmpLoadsAnExtensionBesideTheUsers(t *testing.T) {
	clitest.WantExtension(t, addExtension, "agent-manager-omp.ts", `["session_start","session_switch","session_branch"]`, `...["--tool","acme"]`)
}
