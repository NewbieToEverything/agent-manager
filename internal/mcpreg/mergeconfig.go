package mcpreg

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/YoanWai/agent-manager/internal/jsonc"
	"github.com/YoanWai/agent-manager/internal/tmux"
)

// MergeConfig lays config over the JSON config the user keeps in the variable
// name, so the rest of theirs still reaches the CLI.
func MergeConfig(env map[string]string, name string, config []byte) error {
	return mergeConfig(env, name, func(theirs []byte) ([]byte, error) { return overlay(theirs, config) })
}

// MergeConfigUnder lays config under the JSON config the user keeps in the
// variable name, so an entry of theirs wins over ours.
func MergeConfigUnder(env map[string]string, name string, config []byte) error {
	return mergeConfig(env, name, func(theirs []byte) ([]byte, error) { return overlay(config, theirs) })
}

func mergeConfig(env map[string]string, name string, merge func(theirs []byte) ([]byte, error)) error {
	tmux.CarryUserEnv(env, name)
	theirs := env[name]
	if strings.TrimSpace(theirs) == "" {
		theirs = "{}"
	}
	merged, err := jsonc.Plain([]byte(theirs))
	if err == nil {
		merged, err = merge(merged)
	}
	if err != nil {
		return fmt.Errorf("%s is not a JSON object: %w", name, err)
	}
	env[name] = string(merged)
	return nil
}

// overlay lays one config over another, object by object. Values stay as
// written, since the last matching permission rule wins.
func overlay(under, over []byte) ([]byte, error) {
	var below, merged map[string]json.RawMessage
	if err := errors.Join(json.Unmarshal(under, &below), json.Unmarshal(over, &merged)); err != nil {
		return nil, err
	}
	if below == nil || merged == nil {
		return nil, errors.New("it is null")
	}
	for key, value := range below {
		above, both := merged[key]
		switch {
		case !both:
			merged[key] = value
		case value[0] == '{' && above[0] == '{':
			nested, err := overlay(value, above)
			if err != nil {
				return nil, err
			}
			merged[key] = nested
		}
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	// OpenCode expands {file:path} in the text itself, where an escaped & is
	// another path.
	encoder.SetEscapeHTML(false)
	err := encoder.Encode(merged)
	return bytes.TrimSpace(out.Bytes()), err
}
