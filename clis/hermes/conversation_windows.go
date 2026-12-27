//go:build windows

package hermes

import (
	"os"
	"path/filepath"

	"github.com/YoanWai/agent-manager/internal/agentsession"
)

// defaultHome is where hermes keeps its data when HERMES_HOME is unset:
// native Windows hermes uses %LOCALAPPDATA%\hermes, not ~/.hermes (which is
// the WSL layout).
func defaultHome(env agentsession.Env) (string, error) {
	local := env.Get("LOCALAPPDATA")
	if local == "" {
		var err error
		if local, err = os.UserCacheDir(); err != nil {
			return "", err
		}
	}
	return filepath.Join(local, "hermes"), nil
}
