//go:build windows

package lifecyclehook

import (
	"slices"
	"testing"

	"github.com/YoanWai/agent-manager/internal/pwsh"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestMigratedArgvUsesEncodedPowerShell(t *testing.T) {
	command := "echo $env:AM_BODY"
	argv, err := migratedArgv(command)
	testenv.Must(t, err)
	path, err := pwsh.Path()
	testenv.Must(t, err)
	want := []string{path, "-NoProfile", "-NonInteractive", "-EncodedCommand", pwsh.EncodedCommand(command)}
	if !slices.Equal(argv, want) {
		t.Fatalf("argv = %#v, want %#v", argv, want)
	}
}
