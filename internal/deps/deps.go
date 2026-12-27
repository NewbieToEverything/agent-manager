// Package deps reports how to install the external tools agent-manager runs,
// so a missing binary names the command that fixes it instead of a bare
// "not found in PATH". Agent CLIs use the vendor's portable installer, which
// their own folder names; tmux and git use the package manager on this
// machine.
package deps

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
)

var lookPath = exec.LookPath
var getUID = os.Getuid

type manager struct {
	bin     string
	install string
}

// Native package managers come before brew on Linux, where a Homebrew install
// is the exception. macOS uses Homebrew alone, and installs it when it is absent.
var linuxManagers = []manager{
	{"apt-get", "sudo apt-get update && sudo apt-get install -y "},
	{"dnf", "sudo dnf install -y "},
	{"pacman", "sudo pacman -S --needed "},
	{"zypper", "sudo zypper install -y "},
	{"apk", "sudo apk add "},
	{"brew", "brew install "},
}

// homebrewSetup installs Homebrew, then the packages. A Mac without
// Homebrew has no tmux package to offer otherwise.
const homebrewSetup = `/bin/bash -c "$(curl -fsSL https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh)" && eval "$(/opt/homebrew/bin/brew shellenv 2>/dev/null || /usr/local/bin/brew shellenv)" && brew install `

var windowsManagers = []manager{
	{"scoop", "scoop install "},
	{"choco", "choco install -y "},
}

// windowsPackages are winget ids. A bare name search stops to ask which
// package, and winget is present on a current Windows install when scoop
// and choco are not.
var windowsPackages = map[string]string{
	"git":  "winget install --id Git.Git -e",
	"pwsh": "winget install --id Microsoft.PowerShell -e",
}

// windowsPrograms are the vendor installers for what the manager itself runs
// on native Windows.
var windowsPrograms = map[string]string{
	"psmux": "winget install --id marlocarlo.psmux -e",
}

// Recipe is how a program's vendor has it installed. It wins over a package
// manager, which would guess at a package sharing the program's name.
type Recipe struct {
	// Unix is the vendor's one line. It is the same command on macOS, Linux,
	// and WSL.
	Unix string `toml:"unix"`
	// UnixRun stands in for Unix when its installer leaves the program at
	// UnixLeaves, off the PATH: the script runs it and links the program on.
	UnixRun    string `toml:"unix_run"`
	UnixLeaves string `toml:"unix_leaves"`
	// Windows is the vendor's line for PowerShell, where the curl installers
	// do not run.
	Windows string `toml:"windows"`
	// NPM is the package to install where the vendor has no line above, and
	// WindowsNPM the package with its flags on Windows alone.
	NPM        string `toml:"npm"`
	WindowsNPM string `toml:"windows_npm"`
}

// Command is the install command the setup dialog offers to run, empty
// when there is none to offer. Only a program with a vendor installer has
// one: a package-manager line is built from the program's own command name,
// so for a custom CLI it would install whatever package happens to share
// that name. Those stay a suggestion to read.
func (r Recipe) Command(binary string) string {
	return r.command(runtime.GOOS, binary)
}

func (r Recipe) command(goos, binary string) string {
	if goos == "windows" {
		switch {
		case r.Windows != "":
			return r.Windows
		case r.WindowsNPM != "":
			return windowsNpm(r.WindowsNPM)
		case r.NPM != "":
			return windowsNpm(r.NPM)
		}
		return windowsPrograms[binary]
	}
	switch {
	case r.UnixRun != "":
		return unixPublish(r.UnixRun, r.UnixLeaves, binary)
	case r.Unix != "":
		return r.Unix
	case r.NPM != "":
		return unixNpm(binary, r.NPM)
	}
	return ""
}

// Shown is the install command as the dialog prints and copies it: the
// vendor's one line, where Command may be the script that carries it out,
// which would fill the card with shell.
func (r Recipe) Shown(binary string) string {
	return r.shown(runtime.GOOS, binary)
}

func (r Recipe) shown(goos, binary string) string {
	switch {
	case goos != "windows" && r.Unix != "":
		return r.Unix
	case goos != "windows" && r.NPM != "":
		return "npm install -g " + r.NPM
	}
	return r.command(goos, binary)
}

// Hint names the command that installs binary, or the package manager that
// would.
func (r Recipe) Hint(binary string) string {
	return r.hint(runtime.GOOS, binary)
}

func (r Recipe) hint(goos, binary string) string {
	if command := r.shown(goos, binary); command != "" {
		return "install it with: " + command
	}
	if command := installCommand(goos, binary); command != "" {
		return "install it with: " + command
	}
	return "install " + binary + " with your package manager"
}

// Hint is Recipe.Hint for a program no CLI folder describes.
func Hint(tool string) string {
	return Recipe{}.Hint(tool)
}

func installCommand(goos, tool string) string {
	if goos == "darwin" {
		if _, err := lookPath("brew"); err != nil {
			return homebrewSetup + tool
		}
		return "brew install " + tool
	}
	if goos == "windows" {
		if command := windowsPackages[tool]; command != "" {
			if _, err := lookPath("winget"); err == nil {
				return command
			}
		}
	}
	candidates := linuxManagers
	switch goos {
	case "windows":
		candidates = windowsManagers
	}
	for _, candidate := range candidates {
		if _, err := lookPath(candidate.bin); err != nil {
			continue
		}
		command := privilegedInstall(candidate.install)
		if command == "" {
			continue
		}
		return command + tool
	}
	return ""
}

func privilegedInstall(command string) string {
	if !strings.Contains(command, "sudo ") {
		return command
	}
	if getUID() == 0 {
		return strings.ReplaceAll(command, "sudo ", "")
	}
	if _, err := lookPath("sudo"); err == nil {
		return command
	}
	return ""
}
