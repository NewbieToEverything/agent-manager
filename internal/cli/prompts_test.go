package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestPromptsBeforeFirstLaunch(t *testing.T) {
	fresh := func() string { return filepath.Join(t.TempDir(), "nested", "profile") }
	var out bytes.Buffer
	testenv.Must(t, runPromptsList(&out, []string{"--json"}, fresh()))
	if got := strings.TrimSpace(out.String()); got != "[]" {
		t.Fatalf("empty profile: %q", got)
	}
	dir := fresh()
	out.Reset()
	testenv.Must(t, runPromptsAdd(&out, []string{"demo", "- hello", "--json"}, dir))
	out.Reset()
	testenv.Must(t, runPromptsList(&out, []string{"--json"}, dir))
	if !strings.Contains(out.String(), "demo") || !strings.Contains(out.String(), "- hello") {
		t.Fatalf("saved prompt missing: %s", &out)
	}
	testenv.Must(t, runPromptsRm(&out, []string{"demo"}, dir))
	if err := runPromptsRm(&out, []string{"demo"}, fresh()); err == nil || !strings.Contains(err.Error(), "saved prompt \"demo\" does not exist") {
		t.Fatalf("remove in empty profile: %v", err)
	}
}

func TestPromptsReportProfileCreationError(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	testenv.Must(t, os.WriteFile(file, nil, 0o600))
	var pathErr *os.PathError
	if err := runPromptsList(&bytes.Buffer{}, nil, filepath.Join(file, "profile")); !errors.As(err, &pathErr) {
		t.Fatalf("expected a filesystem error, got %v", err)
	}
}

func TestPromptsAddReplacesANameGivenWithSurroundingSpaces(t *testing.T) {
	configDir := t.TempDir()
	var out bytes.Buffer
	testenv.Must(t, runPromptsAdd(&out, []string{"Role", "one"}, configDir))
	if err := runPromptsAdd(&out, []string{" Role ", "two"}, configDir); err != nil {
		t.Fatalf("re-adding with spaces: %v", err)
	}
	preset, found, err := settingsStore(t, configDir).SessionPreset("Role")
	if err != nil || !found || preset.Instructions != "two" {
		t.Fatalf("Role = %+v, %t, %v; want its text replaced", preset, found, err)
	}
}
