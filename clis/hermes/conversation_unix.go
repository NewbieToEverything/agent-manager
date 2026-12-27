//go:build !windows

package hermes

import (
	"path/filepath"

	"github.com/YoanWai/agent-manager/internal/agentsession"
)

// defaultHome is where hermes keeps its data when HERMES_HOME is unset.
func defaultHome(env agentsession.Env) (string, error) {
	home, err := env.HomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".hermes"), nil
}
