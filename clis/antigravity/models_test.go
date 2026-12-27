package antigravity

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/catalog"
	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

var fakes = map[string]func() error{
	"antigravity": func() error {
		fmt.Fprintln(os.Stderr, "Fetching available models...")
		return clitest.PrintRecorded(os.Stdout, "models.txt")
	},
	"antigravity-signed-out": func() error {
		if err := clitest.PrintRecorded(os.Stderr, "models_signed_out.txt"); err != nil {
			return err
		}
		os.Exit(1)
		return nil
	},
}

// agy lists each thinking level as a model of its own; the reader folds them
// into one model with its levels, and marks the one agy's settings name.
func TestAntigravityFoldsLevelsIntoEfforts(t *testing.T) {
	home := t.TempDir()
	testenv.SetHome(t, home)
	models := func(saved bool) catalog.Catalog {
		return catalog.Catalog{Models: []catalog.Model{
			{ID: "gemini-3.8-flash", Label: "Gemini 3.8 Flash", Efforts: []string{"high", "medium", "low"}, Default: saved},
			{ID: "claude-sonnet-4-6", Label: "Claude Sonnet 4.6 (Thinking)"},
			{ID: "claude-opus-4-6-thinking", Label: "Claude Opus 4.6 (Thinking)"},
			{ID: "gpt-oss-120b", Label: "GPT-OSS 120B", Efforts: []string{"medium"}},
		}}
	}
	clitest.WantModels(t, readModels, "antigravity", models(false))
	testenv.WriteFile(t, filepath.Join(home, ".gemini", "antigravity-cli", "settings.json"), `{"colorScheme":"dark","model":"Gemini 3.8 Flash (Medium)"}`, time.Now())
	clitest.WantModels(t, readModels, "antigravity", models(true))
	testenv.SetHome(t, t.TempDir())
	underProfile := func(ctx context.Context, command, dir string, vars map[string]string) (catalog.Catalog, error) {
		vars["HOME"], vars["USERPROFILE"] = home, home
		return readModels(ctx, command, dir, vars)
	}
	clitest.WantModels(t, underProfile, "antigravity", models(true))
	clitest.WantModels(t, readModels, "antigravity", models(false))
}

// Business accounts list Claude at four levels, max among them.
func TestAntigravityFoldsTheMaxLevel(t *testing.T) {
	base, label, level := splitLevel("claude-sonnet-5-5-max", "Claude Sonnet 5.5 (Max)")
	if base != "claude-sonnet-5-5" || label != "Claude Sonnet 5.5" || level != "max" {
		t.Fatalf("splitLevel = %q, %q, %q", base, label, level)
	}
}

func TestAReaderThatFailsSaysWhy(t *testing.T) {
	testenv.SetHome(t, t.TempDir())
	if _, err := clitest.Models(t, readModels, "antigravity-signed-out"); err == nil || !strings.Contains(err.Error(), "Please sign in to view available models") {
		t.Fatalf("signed-out agy err = %v", err)
	}
}
