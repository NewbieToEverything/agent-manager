package agentsession

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Env holds the variables an agent launches with over the manager's own.
type Env map[string]string

// ManagerEnv is the environment the manager itself runs in.
var ManagerEnv Env

func (env Env) Get(key string) string {
	for name, value := range env {
		if name == key || runtime.GOOS == "windows" && strings.EqualFold(name, key) {
			return value
		}
	}
	return os.Getenv(key)
}

func (env Env) HomeDir() (string, error) {
	variable := "HOME"
	if runtime.GOOS == "windows" {
		variable = "USERPROFILE"
	}
	if home := env.Get(variable); home != "" {
		return home, nil
	}
	return os.UserHomeDir()
}

func (env Env) environ() []string {
	if len(env) == 0 {
		return nil
	}
	environ := os.Environ()
	for key, value := range env {
		environ = append(environ, key+"="+value)
	}
	return environ
}

// Command finds name on the PATH the launch sets, not the manager's own.
func (env Env) Command(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = env.environ()
	if len(env) == 0 {
		return cmd
	}
	for _, dir := range filepath.SplitList(env.Get("PATH")) {
		if !filepath.IsAbs(dir) {
			continue
		}
		if path, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
			cmd.Path, cmd.Err = path, nil
			return cmd
		}
	}
	cmd.Err = &exec.Error{Name: name, Err: exec.ErrNotFound}
	return cmd
}
