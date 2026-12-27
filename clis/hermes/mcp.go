package hermes

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/hooks"
	"github.com/YoanWai/agent-manager/internal/mcpreg"
	"github.com/YoanWai/agent-manager/internal/tmux"
)

// needsSDK stops the launch of a Hermes whose optional MCP SDK is not
// installed, so no registration can succeed until the package is added to the
// environment Hermes runs in. pip installs it there, and is empty when that
// interpreter cannot be resolved.
func needsSDK(pip string) config.SetupError {
	missing := config.SetupError{
		Binary:  "hermes",
		Command: pip,
		Reason:  "hermes is missing MCP support: install the mcp package into its Python, then spawn again",
		Explained: "Hermes sessions carry the agent-manager MCP tools, and this Hermes cannot load them: its MCP SDK is not installed.\n\n" +
			"Install the mcp package into the Python that runs Hermes, then spawn again.",
	}
	if pip != "" {
		missing.Reason = "hermes is missing MCP support: run " + pip + ", then spawn again"
		missing.Explained = "Hermes sessions carry the agent-manager MCP tools, and this Hermes cannot load them: its MCP SDK is not installed.\n\n" +
			"Run `" + pip + "` to add the mcp package to the Python that runs Hermes, then spawn again."
	}
	return missing
}

type mcpEntry struct {
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	Enabled *bool             `json:"enabled"`
}

func readEntry(ctx context.Context) (mcpEntry, bool) {
	get := mcpreg.Command{Name: "hermes", Args: []string{"config", "get", "mcp_servers." + mcpreg.ServerName, "--json"}}
	for _, item := range os.Environ() {
		if !strings.HasPrefix(item, hooks.EnvSessionID+"=") {
			get.Env = append(get.Env, item)
		}
	}
	out, err := get.Output(ctx)
	if err != nil {
		return mcpEntry{}, false
	}
	var entry mcpEntry
	if json.Unmarshal(out, &entry) != nil {
		return mcpEntry{}, false
	}
	return entry, true
}

func validEntry(entry mcpEntry, exe string) bool {
	return entry.Command == exe && len(entry.Args) == 1 && entry.Args[0] == "mcp" &&
		entry.Env[hooks.EnvSessionID] == "${"+hooks.EnvSessionID+"}" &&
		(entry.Enabled == nil || *entry.Enabled)
}

// register accepts the mcp-add defaults after Hermes verifies the server. A
// stale entry adds an overwrite confirmation first.
func register(ctx context.Context, exe, hooksDir string) error {
	marker := filepath.Join(hooksDir, "mcp-hermes-registered")
	if content, err := os.ReadFile(marker); err == nil && string(content) == exe {
		return nil
	}
	_, existed := readEntry(ctx)
	add := mcpreg.Command{Name: "hermes", Args: []string{"mcp", "add", mcpreg.ServerName,
		"--command", exe,
		"--env", hooks.EnvSessionID + "=${" + hooks.EnvSessionID + "}",
		"--args", "mcp"}}
	if existed {
		add.Stdin = "y\n\n"
	} else {
		add.Stdin = "\n"
	}
	out, err := add.CombinedOutput(ctx)
	if mcpreg.TimedOut(err) {
		return mcpreg.WithTool(err, "hermes")
	}
	// Hermes without its optional SDK refuses to connect but still exits 0
	// after the save-anyway prompt, so the message is the only signal.
	if strings.Contains(string(out), "requires the 'mcp' Python SDK") {
		pip, err := pipCommand(ctx)
		if err != nil {
			return err
		}
		return needsSDK(pip)
	}
	if err != nil {
		return fmt.Errorf("hermes mcp add: %w%s", err, mcpreg.OutputSuffix(out))
	}
	entry, ok := readEntry(ctx)
	if !ok || !validEntry(entry, exe) {
		if ctx.Err() != nil {
			return &mcpreg.TimeoutError{Tool: "hermes", Limit: mcpreg.RegistrationTimeout}
		}
		return fmt.Errorf("hermes mcp add did not save an enabled agent-manager server%s", mcpreg.OutputSuffix(out))
	}
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(marker, []byte(exe), 0o644)
}

// pipx and uv build their environments without a pip module, so the line
// is only offered where the interpreter has one.
func pipCommand(ctx context.Context) (string, error) {
	out, err := mcpreg.Command{Name: "hermes", Args: []string{"--version"}}.Output(ctx)
	if err != nil {
		if mcpreg.TimedOut(err) {
			return "", mcpreg.WithTool(err, "hermes")
		}
		return "", nil
	}
	python := pythonFromVersion(string(out))
	if python == "" {
		return "", nil
	}
	if _, err := (mcpreg.Command{Name: python, Args: []string{"-m", "pip", "--version"}}).Output(ctx); err != nil {
		if mcpreg.TimedOut(err) {
			return "", mcpreg.WithTool(err, "hermes")
		}
		return "", nil
	}
	return tmux.ShellInvoke(python) + " -m pip install mcp", nil
}

func addMCP(ctx context.Context, exe, hooksDir, command string, _ map[string]string) (string, error) {
	return command, register(ctx, exe, hooksDir)
}
