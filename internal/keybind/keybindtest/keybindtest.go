// Package keybindtest builds key bindings for tests.
package keybindtest

import (
	"testing"

	"github.com/YoanWai/agent-manager/internal/keybind"
)

// Binding parses each spec into one key of a binding.
func Binding(t testing.TB, specs ...string) keybind.Binding {
	t.Helper()
	keys := make([]keybind.Key, 0, len(specs))
	for _, spec := range specs {
		key, err := keybind.Parse(spec)
		if err != nil {
			t.Fatalf("Parse(%q): %v", spec, err)
		}
		keys = append(keys, key)
	}
	return keybind.Keys(keys...)
}

// Session is the default session table with its detach, review and editor
// keys replaced.
func Session(t testing.TB, detach, review, editor []string) keybind.Table {
	t.Helper()
	return keybind.DefaultSession().
		With(keybind.Detach, Binding(t, detach...)).
		With(keybind.Review, Binding(t, review...)).
		With(keybind.Editor, Binding(t, editor...))
}
