package clitest

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func NoMCPMarker(t testing.TB, hooksDir, cli string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(hooksDir, "mcp-"+cli+"-registered")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a registration that did not finish left a marker: %v", err)
	}
}
