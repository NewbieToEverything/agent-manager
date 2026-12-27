package tmux

import (
	"os"
	"slices"
	"sort"
	"strings"
)

// afterCreateThemeLoad runs between Create loading the pane theme and writing
// it, while Create holds the push lock. Nil in production; a test sets it to
// drive a push against the held lock and prove the write ordering.
var afterCreateThemeLoad func()

func (d *Driver) Create(id, cwd, command string, env map[string]string, width, height int) error {
	name := sessionName(id)
	// Hold the push lock across loading the theme and the command that
	// writes it, so a concurrent PushPaneTheme cannot land a newer theme
	// between the load and the write and be clobbered by this stale one.
	d.paneThemePush.Lock()
	theme := d.paneTheme.Load()
	var colorFgBg string
	if theme != nil {
		colorFgBg = theme.ColorFgBg
	}
	if afterCreateThemeLoad != nil {
		afterCreateThemeLoad()
	}
	// Launch through a script. Typing the full line with send-keys
	// truncates around 1024 bytes, which breaks long first prompts
	// mid-path. A script has no practical length limit, and handing the
	// pane to the user's shell afterwards matches "type into a shell"
	// (pane stays up). The script also carries the calling client's display
	// environment and clears or sets SSH_* without touching the global table.
	// With neither a command nor a profile there is nothing to hand the pane,
	// so leave tmux's own default-shell/default-command and login shell
	// semantics alone: create the session plain, sync its environment, then
	// respawn the pane once the new session environment is in place.
	var scriptPath string
	if command != "" || len(env) > 0 {
		var err error
		scriptPath, err = writeLaunchScript(id, env, command, colorFgBg)
		if err != nil {
			d.paneThemePush.Unlock()
			return err
		}
	}
	runErr := d.startSession(id, cwd, width, height, scriptPath, theme)
	d.paneThemePush.Unlock()
	if runErr != nil {
		if scriptPath != "" {
			os.Remove(scriptPath)
		}
		return runErr
	}
	if err := d.syncEnvironmentForSession(id); err != nil {
		if scriptPath != "" {
			_ = os.Remove(scriptPath)
		}
		_ = d.Kill(id)
		return err
	}
	if scriptPath == "" {
		if err := d.respawnPane(id, cwd); err != nil {
			_ = d.Kill(id)
			return err
		}
	}
	if err := d.installSessionUX(name); err != nil {
		_ = d.Kill(id)
		return err
	}
	return nil
}

// relaunchHint lands in the pane the moment the agent exits, which is where
// the user is looking when they wonder how to get it back. It names no key:
// the text is fixed at launch, and the revive key can be rebound after.
const relaunchHint = "agent-manager: agent exited - revive it in Agent Manager to relaunch it here."

// envKeysVar lists the keys a launch exported into the pane's shell, so the
// next launch in that pane can unset the ones its environment dropped.
const envKeysVar = "AGENT_MANAGER_ENV_KEYS"

// userEnvPrefix names the copy of a user's own value that a launch exports
// beside the variable itself.
const userEnvPrefix = "AGENT_MANAGER_USER_"

// UserEnv is name as the user set it for this process. What a launch exported
// is for the session this process runs in, so it reads as unset here unless
// CarryUserEnv put it there.
func UserEnv(name string) string {
	if slices.Contains(strings.Fields(os.Getenv(envKeysVar)), name) {
		name = userEnvPrefix + name
	}
	return os.Getenv(name)
}

// CarryUserEnv exports the user's own value of name in a launch that has none
// from its profile. A pane inherits what its tmux server was started with,
// which can be older than the shell the user is in now.
func CarryUserEnv(env map[string]string, name string) {
	if _, set := env[name]; set {
		return
	}
	if theirs := UserEnv(name); theirs != "" {
		env[name], env[userEnvPrefix+name] = theirs, theirs
	}
}

func sortedKeys(env map[string]string) []string {
	keys := make([]string, 0, len(env))
	for key := range env {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
