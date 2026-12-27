package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/YoanWai/agent-manager/internal/atomicfile"
	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/store"
)

// An upgrade outdates an answer at once, since each records its binary.
const freshFor = 6 * time.Hour

type cached struct {
	ReadAt  time.Time `json:"read_at"`
	Binary  string    `json:"binary"`
	Vars    string    `json:"vars,omitempty"`
	Catalog Catalog   `json:"catalog"`
}

func cacheDir(configDir string) string { return filepath.Join(configDir, "catalogs") }

// cacheFile names the environment by its hash, since a profile's name can hold
// what a file name cannot, or differ from another only in case.
func cacheFile(configDir, toolName string, env store.EnvProfile) string {
	if env.Name != "" {
		toolName += fmt.Sprintf("@%x", sha256.Sum256([]byte(env.Name)))
	}
	return filepath.Join(cacheDir(configDir), toolName+".json")
}

// VarsStamp changes with any edit of env's variables and holds none of their
// values. It is empty for the manager's own environment.
func VarsStamp(env store.EnvProfile) string {
	if env.Name == "" {
		return ""
	}
	// Marshal sorts the keys and quotes both sides.
	raw, _ := json.Marshal(env.Vars)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

// Cached returns the last answer under env, whether it is fresh, and whether
// there is one. An answer for env's earlier variables is none, since it may
// list another account's models.
func Cached(configDir, toolName string, tool config.CLI, env store.EnvProfile) (Catalog, bool, bool) {
	raw, err := os.ReadFile(cacheFile(configDir, toolName, env))
	if err != nil {
		return Catalog{}, false, false
	}
	var entry cached
	if err := json.Unmarshal(raw, &entry); err != nil || entry.Vars != VarsStamp(env) {
		return Catalog{}, false, false
	}
	fresh := time.Since(entry.ReadAt) < freshFor && entry.Binary == binaryStamp(tool.CatalogCommand)
	return entry.Catalog, fresh, true
}

// Refresh asks from the manager's own directory, so a session an interface
// opens to answer never lands where a real session works.
func Refresh(ctx context.Context, configDir, toolName string, tool config.CLI, env store.EnvProfile) (Catalog, error) {
	if err := tool.CheckInstalled(tool.CatalogCommand); err != nil {
		return Catalog{}, err
	}
	if err := config.CheckVersion(tool); err != nil {
		return Catalog{}, err
	}
	work := filepath.Join(cacheDir(configDir), "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		return Catalog{}, err
	}
	cat, err := Fetch(ctx, tool.Models, tool.CatalogCommand, work, env.Vars)
	if err != nil {
		return Catalog{}, err
	}
	return cat, Keep(configDir, toolName, tool, env, cat)
}

// Keep stores cat as the tool's answer under env as of now.
func Keep(configDir, toolName string, tool config.CLI, env store.EnvProfile, cat Catalog) error {
	raw, err := json.Marshal(cached{ReadAt: time.Now(), Binary: binaryStamp(tool.CatalogCommand), Vars: VarsStamp(env), Catalog: cat})
	if err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if env.Name != "" {
		mode = 0o600
	}
	return atomicfile.WriteFile(cacheFile(configDir, toolName, env), raw, mode)
}

// Load is the fresh answer when there is one, asked again otherwise.
// The version check comes first so a kept answer cannot skip it.
func Load(ctx context.Context, configDir, toolName string, tool config.CLI, env store.EnvProfile) (Catalog, error) {
	if err := config.CheckVersion(tool); err != nil {
		return Catalog{}, err
	}
	if cat, fresh, ok := Cached(configDir, toolName, tool, env); ok && fresh {
		return cat, nil
	}
	return Refresh(ctx, configDir, toolName, tool, env)
}

// binaryStamp changes with an upgrade in place, as the mtime does.
func binaryStamp(command string) string {
	name, _, _ := strings.Cut(command, " ")
	path, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%s@%d", path, info.ModTime().UnixNano())
}
