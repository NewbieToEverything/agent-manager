package gemini

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/YoanWai/agent-manager/internal/mcpreg"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestApplyGeminiSkipsWhenMarkerMatches(t *testing.T) {
	dir := t.TempDir()
	testenv.Must(t, os.WriteFile(filepath.Join(dir, "mcp-gemini-registered"), []byte("/opt/bin/agent-manager"), 0o644))
	command, err := mcpreg.Apply(addMCP, "/opt/bin/agent-manager", dir, "gemini", map[string]string{})
	testenv.Must(t, err)
	if command != "gemini" {
		t.Fatalf("command = %q", command)
	}
}
