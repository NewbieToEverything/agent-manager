package cursor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/YoanWai/agent-manager/internal/atomicfile"
	"github.com/YoanWai/agent-manager/internal/jsonc"
	"github.com/YoanWai/agent-manager/internal/mcpreg"
)

type mcpServer struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

// Cursor reads MCP servers from ~/.cursor/mcp.json. CURSOR_CONFIG_DIR
// redirects the chat store and leaves this file where it is.
func mcpPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".cursor", "mcp.json"), nil
}

func register(ctx context.Context, exe string) error {
	path, err := mcpPath()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	settings := map[string]json.RawMessage{}
	perm := os.FileMode(0o600)
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	default:
		plain, err := jsonc.Plain(data)
		if err != nil {
			return fmt.Errorf("cursor mcp %s: %w", path, err)
		}
		if err := json.Unmarshal(plain, &settings); err != nil {
			return fmt.Errorf("cursor mcp %s: %w", path, err)
		}
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		perm = info.Mode().Perm()
	}
	if settings == nil {
		return fmt.Errorf("cursor mcp %s: expected an object", path)
	}
	servers := map[string]json.RawMessage{}
	if raw, ok := settings["mcpServers"]; ok {
		if err := json.Unmarshal(raw, &servers); err != nil {
			return fmt.Errorf("cursor mcp %s: mcpServers: %w", path, err)
		}
		// JSON null unmarshals to a nil map. Cursor reads that as no servers.
		if servers == nil {
			servers = map[string]json.RawMessage{}
		}
	}
	entry, err := json.Marshal(mcpServer{Command: exe, Args: []string{"mcp"}})
	if err != nil {
		return err
	}
	var existing bytes.Buffer
	if json.Compact(&existing, servers[mcpreg.ServerName]) != nil || !bytes.Equal(existing.Bytes(), entry) {
		servers[mcpreg.ServerName] = entry
		if settings["mcpServers"], err = json.Marshal(servers); err != nil {
			return err
		}
		out, err := json.MarshalIndent(settings, "", "  ")
		if err != nil {
			return err
		}
		if err := atomicfile.WriteFile(path, append(out, '\n'), perm); err != nil {
			return err
		}
	}
	// Enable on every launch so a server the user turned off comes back.
	return enableServer(ctx)
}

func enableServer(ctx context.Context) error {
	out, err := mcpreg.Command{Name: "cursor-agent", Args: []string{"mcp", "enable", mcpreg.ServerName}}.CombinedOutput(ctx)
	if mcpreg.TimedOut(err) {
		return mcpreg.WithTool(err, "cursor")
	}
	if err != nil {
		return fmt.Errorf("cursor-agent mcp enable: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func addMCP(ctx context.Context, exe, _, command string, _ map[string]string) (string, error) {
	return command, register(ctx, exe)
}
