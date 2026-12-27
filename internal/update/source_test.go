package update

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func stubSourceSeams(t *testing.T, helpers map[string]string, owned bool) {
	t.Helper()
	origLook := lookPath
	origOwns := pacmanOwns
	t.Cleanup(func() {
		lookPath = origLook
		pacmanOwns = origOwns
	})
	lookPath = func(name string) (string, error) {
		if path, ok := helpers[name]; ok {
			return path, nil
		}
		return "", errors.New("not found")
	}
	pacmanOwns = func(string) bool { return owned }
}

func TestDetectManager(t *testing.T) {
	cases := []struct {
		label       string
		source      string
		path        string
		helpers     map[string]string
		pacmanOwned bool
		wantName    string
		wantCommand string
		wantAdvice  bool
	}{
		{
			label:       "caskroom upgrades the tap cask",
			path:        "/opt/homebrew/Caskroom/agent-manager/0.19.0/agent-manager",
			wantName:    "Homebrew",
			wantCommand: "brew upgrade --cask yoanwai/tap/agent-manager",
		},
		{
			label:       "cellar upgrades the formula",
			path:        "/opt/homebrew/Cellar/agent-manager/0.19.0/bin/agent-manager",
			wantName:    "Homebrew",
			wantCommand: "brew upgrade agent-manager",
		},
		{
			label:       "linuxbrew opt tree",
			path:        "/home/linuxbrew/.linuxbrew/opt/agent-manager/bin/agent-manager",
			wantName:    "Homebrew",
			wantCommand: "brew upgrade agent-manager",
		},
		{
			label:       "homebrew ldflag without a brew path",
			source:      "Homebrew",
			path:        "/usr/local/bin/agent-manager",
			wantName:    "Homebrew",
			wantCommand: "brew upgrade agent-manager",
		},
		{
			label:       "mise install dir",
			path:        "/Users/user/.local/share/mise/installs/ubi-yoan-wai-agent-manager/0.19.0/agent-manager",
			wantName:    "mise",
			wantCommand: "mise upgrade --bump ubi:YoanWai/agent-manager",
		},
		{
			label:       "mise custom data dir",
			path:        "/data/tools/installs/ubi-yoan-wai-agent-manager/0.20.0/agent-manager",
			wantName:    "mise",
			wantCommand: "mise upgrade --bump ubi:YoanWai/agent-manager",
		},
		{
			label:       "mise install dir under the new repo",
			path:        "/Users/user/.local/share/mise/installs/ubi-wainmann-agent-manager/0.46.0/agent-manager",
			wantName:    "mise",
			wantCommand: "mise upgrade --bump ubi:wainmann/agent-manager",
		},
		{
			label:       "mise custom data dir under the new repo",
			path:        "/data/tools/installs/ubi-wainmann-agent-manager/0.46.0/agent-manager",
			wantName:    "mise",
			wantCommand: "mise upgrade --bump ubi:wainmann/agent-manager",
		},
		{
			label:       "mise github backend install dir",
			path:        "/Users/user/.local/share/mise/installs/github-wainmann-agent-manager/0.47.1/agent-manager",
			wantName:    "mise",
			wantCommand: "mise upgrade --bump github:wainmann/agent-manager",
		},
		{
			label:       "mise github backend custom data dir",
			path:        "/data/tools/installs/github-wainmann-agent-manager/0.47.1/agent-manager",
			wantName:    "mise",
			wantCommand: "mise upgrade --bump github:wainmann/agent-manager",
		},
		{
			label:       "mise github backend under the earlier repo",
			path:        "/Users/user/.local/share/mise/installs/github-yoan-wai-agent-manager/0.47.1/agent-manager",
			wantName:    "mise",
			wantCommand: "mise upgrade --bump github:YoanWai/agent-manager",
		},
		{
			label:       "pacman owned with yay",
			path:        "/usr/bin/agent-manager",
			helpers:     map[string]string{"yay": "/usr/bin/yay"},
			pacmanOwned: true,
			wantName:    "yay",
			wantCommand: "yay -S agent-manager-bin",
		},
		{
			label:       "pacman owned with paru only",
			path:        "/usr/bin/agent-manager",
			helpers:     map[string]string{"paru": "/usr/bin/paru"},
			pacmanOwned: true,
			wantName:    "paru",
			wantCommand: "paru -S agent-manager-bin",
		},
		{
			label:       "pacman owned without a helper",
			path:        "/usr/bin/agent-manager",
			pacmanOwned: true,
			wantName:    "pacman",
			wantAdvice:  true,
		},
		{
			label:      "nix store is updated through nix",
			path:       "/nix/store/0c1s7yb9hv2y1wkgvyd4jp3spdcyv0b0-agent-manager-0.39.0/bin/agent-manager",
			wantName:   "Nix",
			wantAdvice: true,
		},
		{
			label: "another ubi tool is direct",
			path:  "/Users/user/.local/share/mise/installs/ubi-other-user-agent-manager/1.0.0/agent-manager",
		},
		{
			label: "another github backend tool is direct",
			path:  "/Users/user/.local/share/mise/installs/github-other-user-agent-manager/1.0.0/agent-manager",
		},
		{
			label: "install script dir is direct",
			path:  "/Users/user/.local/bin/agent-manager",
		},
		{
			label: "gopath is direct",
			path:  "/Users/user/go/bin/agent-manager",
		},
		{
			label: "manual opt prefix is direct",
			path:  "/opt/agent-manager/bin/agent-manager",
		},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			stubSourceSeams(t, tc.helpers, tc.pacmanOwned)
			origSource := buildSource
			buildSource = tc.source
			t.Cleanup(func() { buildSource = origSource })

			manager := DetectManager(tc.path)
			if manager.Name != tc.wantName {
				t.Fatalf("Name = %q, want %q", manager.Name, tc.wantName)
			}
			if manager.String() != tc.wantCommand {
				t.Fatalf("Command = %q, want %q", manager.String(), tc.wantCommand)
			}
			if (manager.Advice != "") != tc.wantAdvice {
				t.Fatalf("Advice = %q, wantAdvice %v", manager.Advice, tc.wantAdvice)
			}
			if manager.Delegated() != (tc.wantCommand != "") {
				t.Fatalf("Delegated() = %v with command %q", manager.Delegated(), tc.wantCommand)
			}
		})
	}
}

func TestBrewUpgradesRefreshFirst(t *testing.T) {
	stubSourceSeams(t, nil, false)
	for _, path := range []string{
		"/opt/homebrew/Caskroom/agent-manager/0.47.1/agent-manager",
		"/opt/homebrew/Cellar/agent-manager/0.47.1/bin/agent-manager",
	} {
		env := strings.Join(DetectManager(path).UpgradeCommand().Env, "\n")
		for _, want := range []string{"HOMEBREW_NO_AUTO_UPDATE=", "HOMEBREW_AUTO_UPDATE_SECS=0"} {
			if !strings.Contains(env, want) {
				t.Fatalf("%s: upgrade env lacks %s", path, want)
			}
		}
	}
}

func TestDetectManagerFollowsSymlink(t *testing.T) {
	stubSourceSeams(t, nil, false)
	dir := t.TempDir()
	caskroom := filepath.Join(dir, "Caskroom", "agent-manager", "0.19.0")
	testenv.Must(t, os.MkdirAll(caskroom, 0o755))
	real := filepath.Join(caskroom, "agent-manager")
	testenv.Must(t, os.WriteFile(real, []byte("cask build"), 0o755))
	link := filepath.Join(dir, "bin", "agent-manager")
	testenv.Must(t, os.MkdirAll(filepath.Dir(link), 0o755))
	testenv.Must(t, os.Symlink(real, link))
	manager := DetectManager(link)
	if manager.String() != "brew upgrade --cask yoanwai/tap/agent-manager" {
		t.Fatalf("symlink into Caskroom got %q", manager.String())
	}
}

func TestDetectScoopManager(t *testing.T) {
	stubSourceSeams(t, nil, false)
	cases := []struct {
		label string
		path  string
		root  string
		key   string
		want  bool
	}{
		{label: "user version", path: `C:\Users\Jane\scoop\apps\agent-manager\0.43.0\agent-manager.exe`, want: true},
		{label: "current junction", path: `C:\Users\Jane\scoop\apps\agent-manager\current\agent-manager.exe`, want: true},
		{label: "global", path: `C:\ProgramData\scoop\apps\agent-manager\current\agent-manager.exe`, want: true},
		{label: "case and spaces", path: `C:\Users\Jane Doe\SCOOP\APPS\Agent-Manager\current\agent-manager.exe`, want: true},
		{label: "forward slashes", path: "C:/scoop/apps/agent-manager/current/agent-manager.exe", want: true},
		{label: "custom root", key: "SCOOP", root: `D:\My Tools\`, path: `d:\my tools\apps\agent-manager\0.43.0\agent-manager.exe`, want: true},
		{label: "custom global root", key: "SCOOP_GLOBAL", root: "D:/GlobalTools", path: `D:\GlobalTools\apps\agent-manager\current\agent-manager.exe`, want: true},
		{label: "other package", path: `C:\Users\Jane\scoop\apps\another-app\current\agent-manager.exe`},
		{label: "package prefix", path: `C:\Users\Jane\scoop\apps\agent-manager-copy\current\agent-manager.exe`},
		{label: "root prefix", key: "SCOOP", root: `D:\Tools`, path: `D:\Tools-copy\apps\agent-manager\current\agent-manager.exe`},
		{label: "directory suffix", path: `C:\Users\Jane\not-scoop\apps\agent-manager\current\agent-manager.exe`},
		{label: "manual install", path: `C:\Users\Jane\AppData\Local\Programs\agent-manager\agent-manager.exe`},
		{label: "manual install beside a custom root", key: "SCOOP", root: `D:\Tools`, path: `C:\Users\Jane\AppData\Local\Programs\agent-manager\agent-manager.exe`},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			t.Setenv("SCOOP", "")
			t.Setenv("SCOOP_GLOBAL", "")
			if tc.key != "" {
				t.Setenv(tc.key, tc.root)
			}
			manager := DetectManager(tc.path)
			if !tc.want {
				if manager.Name != "" || manager.Advice != "" || manager.Delegated() {
					t.Fatalf("direct install detected as %+v", manager)
				}
				return
			}
			if manager.Name != "Scoop" || manager.Delegated() {
				t.Fatalf("Scoop install must block the in-place update, got %+v", manager)
			}
			if manager.Advice != "installed with Scoop. Close agent-manager, then run scoop update, then scoop update agent-manager. For a global install, add --global to the second command in an elevated PowerShell." {
				t.Fatalf("Scoop advice = %q", manager.Advice)
			}
		})
	}
}

func TestDetectScoopManagerFollowsSymlink(t *testing.T) {
	stubSourceSeams(t, nil, false)
	dir := t.TempDir()
	version := filepath.Join(dir, "scoop", "apps", "agent-manager", "0.43.0")
	testenv.Must(t, os.MkdirAll(version, 0o755))
	link := filepath.Join(dir, "scoop", "apps", "agent-manager", "current")
	testenv.Must(t, os.Symlink(version, link))
	testenv.Must(t, os.WriteFile(filepath.Join(version, "agent-manager.exe"), []byte("Scoop build"), 0o755))
	manager := DetectManager(filepath.Join(link, "agent-manager.exe"))
	if manager.Name != "Scoop" || manager.Advice == "" || manager.Delegated() {
		t.Fatalf("symlink into Scoop got %+v", manager)
	}
}

func TestDetectScoopCustomRootFollowsSymlink(t *testing.T) {
	stubSourceSeams(t, nil, false)
	base := t.TempDir()
	real := filepath.Join(base, "My Tools")
	rootLink := filepath.Join(base, "scoop-root")
	testenv.Must(t, os.MkdirAll(real, 0o755))
	testenv.Must(t, os.Symlink(real, rootLink))
	// SCOOP points at the link. The binary resolves through that link and
	// through current, the way a Windows short path or junction does.
	t.Setenv("SCOOP", rootLink)
	t.Setenv("SCOOP_GLOBAL", "")
	version := filepath.Join(real, "apps", "agent-manager", "0.43.0")
	testenv.Must(t, os.MkdirAll(version, 0o755))
	current := filepath.Join(real, "apps", "agent-manager", "current")
	testenv.Must(t, os.Symlink(version, current))
	testenv.Must(t, os.WriteFile(filepath.Join(version, "agent-manager.exe"), []byte("Scoop build"), 0o755))
	launch := filepath.Join(rootLink, "apps", "agent-manager", "current", "agent-manager.exe")
	manager := DetectManager(launch)
	if manager.Name != "Scoop" || manager.Advice == "" || manager.Delegated() {
		t.Fatalf("custom Scoop root symlink got %+v", manager)
	}
}

func TestDetectWingetManager(t *testing.T) {
	stubSourceSeams(t, nil, false)
	cases := []struct {
		label string
		path  string
		want  bool
	}{
		{label: "user package", path: `C:\Users\Jane\AppData\Local\Microsoft\WinGet\Packages\YoanWai.AgentManager_Microsoft.Winget.Source_8wekyb3d8bbwe\agent-manager.exe`, want: true},
		{label: "machine package", path: `C:\Program Files\WinGet\Packages\YoanWai.AgentManager_Microsoft.Winget.Source_8wekyb3d8bbwe\agent-manager.exe`, want: true},
		{label: "custom package root", path: `D:\My Tools\YoanWai.AgentManager_Microsoft.Winget.Source_8wekyb3d8bbwe\agent-manager.exe`, want: true},
		{label: "package in lower case", path: `c:\users\jane\appdata\local\microsoft\winget\packages\yoanwai.agentmanager_microsoft.winget.source_8wekyb3d8bbwe\agent-manager.exe`, want: true},
		{label: "package in upper case", path: `C:\USERS\JANE\APPDATA\LOCAL\MICROSOFT\WINGET\PACKAGES\YOANWAI.AGENTMANAGER_MICROSOFT.WINGET.SOURCE_8WEKYB3D8BBWE\AGENT-MANAGER.EXE`, want: true},
		{label: "package with forward slashes", path: "C:/Users/Jane/AppData/Local/Microsoft/WinGet/Packages/YoanWai.AgentManager_Microsoft.Winget.Source_8wekyb3d8bbwe/agent-manager.exe", want: true},
		{label: "user alias", path: `C:\Users\Jane\AppData\Local\Microsoft\WinGet\Links\agent-manager.exe`, want: true},
		{label: "machine alias", path: `C:\Program Files\WinGet\Links\agent-manager.exe`, want: true},
		{label: "alias in mixed case", path: `c:\users\jane\appdata\local\microsoft\winget\LINKS\Agent-Manager.EXE`, want: true},
		{label: "other package", path: `C:\Users\Jane\AppData\Local\Microsoft\WinGet\Packages\Another.App_Microsoft.Winget.Source_8wekyb3d8bbwe\agent-manager.exe`},
		{label: "package prefix", path: `C:\Users\Jane\AppData\Local\Microsoft\WinGet\Packages\YoanWai.AgentManager.Copy_Microsoft.Winget.Source_8wekyb3d8bbwe\agent-manager.exe`},
		{label: "package suffix", path: `C:\Users\Jane\AppData\Local\Microsoft\WinGet\Packages\Not.YoanWai.AgentManager_Microsoft.Winget.Source_8wekyb3d8bbwe\agent-manager.exe`},
		{label: "winget download", path: `C:\Users\Jane\Downloads\YoanWai.AgentManager_0.51.0\agent-manager.exe`},
		{label: "links folder outside winget", path: `C:\Users\Jane\Links\agent-manager.exe`},
		{label: "manual install", path: `C:\Users\Jane\AppData\Local\Programs\agent-manager\agent-manager.exe`},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			manager := DetectManager(tc.path)
			if !tc.want {
				if manager.Name != "" || manager.Advice != "" || manager.Delegated() {
					t.Fatalf("direct install detected as %+v", manager)
				}
				return
			}
			if manager.Name != "winget" || manager.Delegated() {
				t.Fatalf("winget install must block the in-place update, got %+v", manager)
			}
			if manager.Advice != "installed with winget. Kill every live session, close agent-manager, then run winget upgrade --id YoanWai.AgentManager -e. For a machine-wide install, run it in an elevated PowerShell." {
				t.Fatalf("winget advice = %q", manager.Advice)
			}
		})
	}
}

func TestDetectWingetManagerThroughSymlink(t *testing.T) {
	stubSourceSeams(t, nil, false)
	for _, tc := range []struct{ label, link, target string }{
		{"link into the package", "bin/agent-manager.exe", "Packages/YoanWai.AgentManager_Microsoft.Winget.Source_8wekyb3d8bbwe/agent-manager.exe"},
		{"alias to an install made with --location", "WinGet/Links/agent-manager.exe", "Tools/agent-manager.exe"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			dir := t.TempDir()
			link, target := filepath.Join(dir, tc.link), filepath.Join(dir, tc.target)
			testenv.Must(t, os.MkdirAll(filepath.Dir(link), 0o755))
			testenv.Must(t, os.MkdirAll(filepath.Dir(target), 0o755))
			testenv.Must(t, os.WriteFile(target, []byte("winget build"), 0o755))
			testenv.Must(t, os.Symlink(target, link))
			if manager := DetectManager(link); manager.Name != "winget" || manager.Advice == "" || manager.Delegated() {
				t.Fatalf("symlink to a winget install got %+v", manager)
			}
		})
	}
}

func TestPacmanOwnsOffLinux(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("exercises the non-linux short circuit")
	}
	if pacmanOwnsPath("/usr/bin/agent-manager") {
		t.Fatal("pacman ownership must be linux-only")
	}
}

func TestRestartTargetStaysWithTheOriginalInstall(t *testing.T) {
	stubSourceSeams(t, map[string]string{"agent-manager": "/another/install/agent-manager"}, false)
	for _, tc := range []struct{ path, want string }{
		{"/opt/homebrew/Caskroom/agent-manager/0.47.1/agent-manager", "/opt/homebrew/bin/agent-manager"},
		{"/usr/local/Cellar/agent-manager/0.47.1/bin/agent-manager", "/usr/local/bin/agent-manager"},
		{"/home/linuxbrew/.linuxbrew/Cellar/agent-manager/0.47.1/bin/agent-manager", "/home/linuxbrew/.linuxbrew/bin/agent-manager"},
		{"/opt/homebrew/opt/agent-manager/bin/agent-manager", "/opt/homebrew/bin/agent-manager"},
		{"/usr/bin/agent-manager", "/usr/bin/agent-manager"},
		{"/weird/place/agent-manager", "/weird/place/agent-manager"},
	} {
		if got := RestartTarget(filepath.FromSlash(tc.path)); got != filepath.FromSlash(tc.want) {
			t.Errorf("RestartTarget(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

func TestRestartTargetResolvesLinksBeforeTheVersionDirectoryIsRemoved(t *testing.T) {
	prefix := t.TempDir()
	old := filepath.Join(prefix, "Caskroom", "agent-manager", "0.47.1", "agent-manager")
	testenv.Must(t, os.MkdirAll(filepath.Dir(old), 0o755))
	testenv.Must(t, os.WriteFile(old, nil, 0o755))
	link := filepath.Join(prefix, "custom-link")
	testenv.Must(t, os.Symlink(old, link))
	resolved, err := filepath.EvalSymlinks(prefix)
	testenv.Must(t, err)
	if got, want := RestartTarget(link), filepath.Join(resolved, "bin", "agent-manager"); got != want {
		t.Fatalf("restart target = %q, want %q", got, want)
	}
}
