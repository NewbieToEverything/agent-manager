package grok

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/YoanWai/agent-manager/internal/mcpreg"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestApplyGrokSkipsWhenMarkerMatches(t *testing.T) {
	dir := t.TempDir()
	testenv.Must(t, os.WriteFile(filepath.Join(dir, "mcp-grok-registered"), []byte("/opt/bin/agent-manager"), 0o644))
	command, err := mcpreg.Apply(addMCP, "/opt/bin/agent-manager", dir, "grok", map[string]string{})
	testenv.Must(t, err)
	if command != "grok" {
		t.Fatalf("command = %q", command)
	}
}
