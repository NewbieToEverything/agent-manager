package opencode

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/YoanWai/agent-manager/internal/atomicfile"
	"github.com/YoanWai/agent-manager/internal/jsonc"
	"github.com/YoanWai/agent-manager/internal/sessionreport"
)

//go:embed tui.ts
var plugin string

const cliConfigVar = "OPENCODE_CLI_CONFIG_CONTENT"

// addPlugin loads a CLI plugin that watches the route the TUI shows. A
// subagent's session carries a parent and is not the conversation the user
// is on. The plugin runs in the TUI's own process, so it loads whatever
// server the TUI joins. A plugin list given inline replaces the one in the
// user's cli.json rather than adding to it, so theirs is read and carried
// along, from the variable when they set it and from the file otherwise.
func addPlugin(target sessionreport.Target, command string, env map[string]string) (string, error) {
	dir := filepath.Join(target.HooksDir, "agent-manager-opencode")
	source := target.Fill(plugin)
	if err := atomicfile.WriteIfChanged(filepath.Join(dir, "tui.ts"), []byte(source), 0o644); err != nil {
		return "", err
	}
	config, err := cliConfig()
	if err != nil {
		return sessionreport.Unwired(target, command, err.Error()), nil
	}
	var plugins []json.RawMessage
	if raw, listed := config["plugins"]; listed {
		if err := json.Unmarshal(raw, &plugins); err != nil {
			return sessionreport.Unwired(target, command, "its plugins setting is not a list"), nil
		}
	}
	plugins = append(plugins, json.RawMessage(sessionreport.JSString(fileURL(dir))))
	config["plugins"], _ = json.Marshal(plugins)
	content, err := json.Marshal(config)
	if err != nil {
		return "", err
	}
	env[cliConfigVar] = string(content)
	return command, nil
}

// cliConfig reads, without writing, the CLI settings opencode would
// start from: the inline variable when the user sets one, with the file's
// plugin list under it when the variable names none, since opencode takes
// a list from the variable over the file's and merges the rest.
func cliConfig() (map[string]json.RawMessage, error) {
	config := map[string]json.RawMessage{}
	if inline := os.Getenv(cliConfigVar); inline != "" {
		if err := json.Unmarshal([]byte(inline), &config); err != nil {
			return nil, fmt.Errorf("%s: %w", cliConfigVar, err)
		}
		if config == nil {
			config = map[string]json.RawMessage{}
		}
		if _, listed := config["plugins"]; listed {
			return config, nil
		}
	}
	path, err := cliConfigPath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return config, nil
	}
	if err != nil {
		return nil, err
	}
	plain, _ := jsonc.StripComments(data)
	var file map[string]json.RawMessage
	if err := json.Unmarshal(jsonc.StripTrailingCommas(plain), &file); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if raw, listed := file["plugins"]; listed {
		config["plugins"] = raw
	}
	return config, nil
}

// cliConfigPath follows opencode's own lookup for cli.json.
func cliConfigPath() (string, error) {
	if dir := os.Getenv("OPENCODE_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, "cli.json"), nil
	}
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "opencode", "cli.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "opencode", "cli.json"), nil
}

func fileURL(path string) string {
	slashed := filepath.ToSlash(path)
	if !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed
	}
	return (&url.URL{Scheme: "file", Path: slashed}).String()
}
