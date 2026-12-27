package update

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Manager describes who owns the installed binary. A delegated manager
// carries the upgrade command that replaces the in-place download, and
// Advice names the command to run by hand when none is runnable here.
type Manager struct {
	Name    string
	Command []string
	Advice  string
	env     []string
	channel channel
}

func (m Manager) Delegated() bool { return len(m.Command) > 0 }

func (m Manager) String() string { return strings.Join(m.Command, " ") }

// UpgradeCommand is Command ready to run, with the manager's environment.
func (m Manager) UpgradeCommand() *exec.Cmd {
	command := exec.Command(m.Command[0], m.Command[1:]...)
	command.Env = append(os.Environ(), m.env...)
	// mise --bump edits the config it resolves from here; the install is global.
	if home, err := os.UserHomeDir(); err == nil && m.channel.miseSlug != "" {
		command.Dir = home
	}
	return command
}

// brewRefreshEnv makes brew fetch before upgrading. Its auto-update is skipped
// when another brew command ran recently or the user turned it off, and the
// upgrade then exits 0 against a stale list.
var brewRefreshEnv = []string{"HOMEBREW_NO_AUTO_UPDATE=", "HOMEBREW_AUTO_UPDATE_SECS=0"}

// Test seams: lookPath finds upgrade helpers, pacmanOwns asks pacman
// whether it installed the binary.
var (
	lookPath   = exec.LookPath
	pacmanOwns = pacmanOwnsPath
)

// DetectManager reports which package manager owns the binary at execPath,
// from the ldflag package managers inject and the resolved install path.
// The zero Manager means the install is direct (install script, go install,
// manual download) and self-updates in place.
func DetectManager(execPath string) Manager {
	path := execPath
	if resolved, err := filepath.EvalSymlinks(execPath); err == nil {
		path = resolved
	}
	slashPath := filepath.ToSlash(path)
	miseSlug := miseManaged(slashPath)
	switch {
	case scoopManaged(slashPath):
		// Scoop refuses to update an app while its binary is running.
		return Manager{Name: "Scoop", channel: scoopChannel, Advice: "installed with Scoop. Close agent-manager, then run scoop update, then scoop update agent-manager. For a global install, add --global to the second command in an elevated PowerShell."}
	case wingetManaged(execPath), wingetManaged(slashPath):
		// winget deletes the old binary, and Windows refuses that while the
		// manager or a live session's MCP server runs from it.
		return Manager{Name: "winget", channel: wingetChannel, Advice: "installed with winget. Kill every live session, close agent-manager, then run winget upgrade --id YoanWai.AgentManager -e. For a machine-wide install, run it in an elevated PowerShell."}
	case homebrewTree(slashPath) == "Caskroom":
		return Manager{Name: "Homebrew", Command: []string{"brew", "upgrade", "--cask", "yoanwai/tap/agent-manager"}, env: brewRefreshEnv, channel: caskChannel}
	case buildSource == "Homebrew" || homebrewTree(slashPath) != "":
		return Manager{Name: "Homebrew", Command: []string{"brew", "upgrade", "agent-manager"}, env: brewRefreshEnv, channel: coreChannel}
	case miseSlug != "":
		return Manager{Name: "mise", Command: []string{"mise", "upgrade", "--bump", miseSlug}, channel: channel{miseSlug: miseSlug}}
	case strings.HasPrefix(slashPath, "/nix/store/"):
		// The store is read-only, and the user's Nix profile or config owns the install.
		return Manager{Name: "Nix", Advice: "installed with Nix; update it through Nix, for example: nix profile upgrade agent-manager"}
	case pacmanOwns(path):
		return archManager()
	}
	return Manager{}
}

func scoopManaged(path string) bool {
	path = strings.ToLower(strings.ReplaceAll(path, `\`, "/"))
	if scoopLayout(path) {
		return true
	}
	for _, key := range []string{"SCOOP", "SCOOP_GLOBAL"} {
		root := os.Getenv(key)
		if root == "" {
			continue
		}
		// The running binary is already resolved. A Scoop root can be a
		// junction or a Windows short path, so resolve it the same way
		// before comparing prefixes.
		if resolved, err := filepath.EvalSymlinks(root); err == nil {
			root = resolved
		}
		root = strings.TrimRight(strings.ToLower(strings.ReplaceAll(root, `\`, "/")), "/")
		if root != "" && strings.HasPrefix(path, root+"/apps/agent-manager/") {
			return true
		}
	}
	return false
}

// scoopLayout matches Scoop's default tree: a directory named scoop, then
// apps, then agent-manager. The name has to be the whole segment. A
// directory such as not-scoop is a normal install, and the in-place
// updater still replaces that binary.
func scoopLayout(path string) bool {
	parts := strings.Split(path, "/")
	for i := 0; i+3 < len(parts); i++ {
		if parts[i] == "scoop" && parts[i+1] == "apps" && parts[i+2] == "agent-manager" {
			return true
		}
	}
	return false
}

// wingetPackage is the folder winget unpacks the package into, named after the
// package and its source. winget download names a folder after the package and
// version instead, and winget does not manage that copy.
const wingetPackage = "yoanwai.agentmanager_microsoft.winget.source_8wekyb3d8bbwe"

// wingetManaged matches that folder under any package root, and the alias
// winget links to the binary, which is the path Windows reports for a process
// started through it. An install made with --location has only the alias.
func wingetManaged(path string) bool {
	path = strings.ToLower(strings.ReplaceAll(path, `\`, "/"))
	return strings.Contains(path, "/"+wingetPackage+"/") || strings.HasSuffix(path, "/winget/links/agent-manager.exe")
}

// homebrewTree reports which Homebrew install tree the path sits in:
// "Caskroom", "Cellar", "opt", or "" when the path is not a brew install.
func homebrewTree(slashPath string) string {
	parts := strings.Split(slashPath, "/")
	for i := 0; i+1 < len(parts); i++ {
		if parts[i+1] != "agent-manager" {
			continue
		}
		switch parts[i] {
		case "Cellar", "Caskroom":
			return parts[i]
		case "opt":
			// Only brew's opt tree counts: /opt/agent-manager is a
			// conventional manual-install prefix, not Homebrew.
			if i > 0 && (parts[i-1] == "homebrew" || parts[i-1] == ".linuxbrew") {
				return parts[i]
			}
		}
	}
	return ""
}

// miseSlugs maps mise's install dir name to the slug it was installed as.
// mise keys an install by the slug it was first registered under, so each
// dir upgrades through its own slug. The docs install through the github
// backend; the ubi dirs cover earlier installs.
var miseSlugs = map[string]string{
	"github-wainmann-agent-manager": "github:wainmann/agent-manager",
	"github-yoan-wai-agent-manager": "github:YoanWai/agent-manager",
	"ubi-yoan-wai-agent-manager":    "ubi:YoanWai/agent-manager",
	"ubi-wainmann-agent-manager":    "ubi:wainmann/agent-manager",
}

// miseManaged matches mise's install layout regardless of MISE_DATA_DIR,
// .../installs/<dir>/<version>/agent-manager, and returns the mise slug the
// dir belongs to, or "" when the path is not a mise install.
func miseManaged(slashPath string) string {
	parts := strings.Split(slashPath, "/")
	for i := 0; i+1 < len(parts); i++ {
		if parts[i] != "installs" {
			continue
		}
		if slug, ok := miseSlugs[parts[i+1]]; ok {
			return slug
		}
	}
	return ""
}

func pacmanOwnsPath(path string) bool {
	if runtime.GOOS != "linux" {
		return false
	}
	pacman, err := lookPath("pacman")
	if err != nil {
		return false
	}
	return exec.Command(pacman, "-Qqo", path).Run() == nil
}

// archManager picks an installed AUR helper; pacman alone cannot build
// agent-manager-bin from the AUR.
func archManager() Manager {
	for _, helper := range []string{"yay", "paru"} {
		if _, err := lookPath(helper); err == nil {
			return Manager{Name: helper, Command: []string{helper, "-S", "agent-manager-bin"}, channel: aurChannel}
		}
	}
	return Manager{Name: "pacman", channel: aurChannel, Advice: "installed with pacman; install an AUR helper first, then: yay -S agent-manager-bin"}
}

// RestartTarget stays within the original install even when PATH names another copy.
func RestartTarget(execPath string) string {
	if resolved, err := filepath.EvalSymlinks(execPath); err == nil {
		execPath = resolved
	}
	path := filepath.ToSlash(execPath)
	if tree := homebrewTree(path); tree != "" {
		prefix, _, _ := strings.Cut(path, "/"+tree+"/agent-manager/")
		return filepath.FromSlash(prefix + "/bin/agent-manager")
	}
	return execPath
}
