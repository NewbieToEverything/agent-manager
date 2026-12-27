package deps

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestUnixNpmUsesGlobalWhenPrefixIsWritable(t *testing.T) {
	home, pathDir, prefix, log := npmFixture(t)
	out, code := runUnixNpm(t, home, pathDir, prefix, log)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	text := readLog(t, log)
	if !strings.Contains(text, "install -g @google/gemini-cli") || strings.Contains(text, "--prefix") || strings.Contains(text, "curl") {
		t.Fatalf("npm log = %q, want a global install", text)
	}
	if got, err := os.Readlink(filepath.Join(pathDir, "gemini")); err != nil || got != filepath.Join(prefix, "bin", "gemini") {
		t.Fatalf("gemini link = %q, %v", got, err)
	}
}

func TestUnixNpmUsesHomePrefixWhenGlobalIsNotWritable(t *testing.T) {
	home, pathDir, prefix, log := npmFixture(t)
	testenv.Must(t, os.Chmod(prefix, 0o555))
	t.Cleanup(func() { _ = os.Chmod(prefix, 0o755) })
	out, code := runUnixNpm(t, home, pathDir, prefix, log)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	text := readLog(t, log)
	wantPrefix := filepath.Join(home, ".local")
	if !strings.Contains(text, "--prefix "+wantPrefix) || strings.Contains(text, "curl") {
		t.Fatalf("npm log = %q, want --prefix %s", text, wantPrefix)
	}
	if got, err := os.Readlink(filepath.Join(pathDir, "gemini")); err != nil || got != filepath.Join(wantPrefix, "bin", "gemini") {
		t.Fatalf("gemini link = %q, %v", got, err)
	}
}

func TestUnixNpmFailsWhenNodeStaysInvisible(t *testing.T) {
	for _, hostNode := range []string{"/usr/bin/node", "/bin/node"} {
		if _, err := os.Stat(hostNode); err == nil {
			t.Skipf("%s stays visible to the recipe", hostNode)
		}
	}
	home, pathDir, prefix, log := npmFixture(t)
	testenv.Must(t, os.Remove(filepath.Join(pathDir, "node")))
	_, code := runUnixNpm(t, home, pathDir, prefix, log)
	if code == 0 {
		t.Fatal("install succeeded with no node on PATH")
	}
	if strings.Contains(readLog(t, log), "curl") {
		t.Fatal("a missing node downloaded Node.js")
	}
}

func TestUnixPublishLinksWhatTheInstallerLeaves(t *testing.T) {
	home, pathDir, _, _ := npmFixture(t)
	leaves := `mkdir -p "$HOME/.acme/bin" && printf '#!/bin/sh\nexit 0\n' > "$HOME/.acme/bin/acme" && chmod 755 "$HOME/.acme/bin/acme"`
	for _, tc := range []struct {
		run  string
		code int
	}{{"true", 1}, {"false", 1}, {leaves, 0}} {
		recipe := Recipe{UnixRun: tc.run, UnixLeaves: "$HOME/.acme/bin/acme"}
		out, code := runShell(t, recipe.command("linux", "acme"), []string{"PATH=" + pathDir + ":/usr/bin:/bin", "HOME=" + home})
		if code != tc.code {
			t.Fatalf("%s: exit %d, want %d\n%s", tc.run, code, tc.code, out)
		}
	}
	if got, err := os.Readlink(filepath.Join(pathDir, "acme")); err != nil || got != filepath.Join(home, ".acme", "bin", "acme") {
		t.Fatalf("acme link = %q, %v", got, err)
	}
}

func TestShellRefusesWindowsNpmPaths(t *testing.T) {
	dir := t.TempDir()
	writeExe(t, filepath.Join(dir, "npm.cmd"), "#!/bin/sh\nexit 0\n")
	writeExe(t, filepath.Join(dir, "npm"), "#!/bin/sh\nexit 0\n")
	script := shellHelpers + `
visible_bin npm.cmd "$1"
echo "cmd:$?"
visible_bin npm "$1"
echo "sh:$?"
first=$(first_writable "/mnt/c/nodejs:$1" || true)
echo "dest:$first"
first_writable "/mnt/c/nodejs" || echo "no-dest"
`
	out, code := runShell(t, script, []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir()}, dir)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	if !strings.Contains(out, "cmd:1") || !strings.Contains(out, "sh:0") || !strings.Contains(out, "dest:"+dir) || !strings.Contains(out, "no-dest") {
		t.Fatalf("output:\n%s", out)
	}
	for _, piece := range []string{"node.exe", "npm.cmd", "$target.exe", "/mnt/*", "aname=drvfs"} {
		if !strings.Contains(shellHelpers, piece) {
			t.Fatalf("shell helpers omit %s", piece)
		}
	}
}

func npmFixture(t *testing.T) (home, pathDir, prefix, log string) {
	t.Helper()
	root := t.TempDir()
	home = filepath.Join(root, "home")
	pathDir = filepath.Join(root, "bin")
	prefix = filepath.Join(root, "prefix")
	log = filepath.Join(root, "npm.log")
	for _, dir := range []string{home, pathDir, prefix} {
		testenv.Must(t, os.MkdirAll(dir, 0o755))
	}
	writeExe(t, filepath.Join(pathDir, "npm"), `#!/bin/sh
printf '%s\n' "$*" >> "$NPM_LOG"
if [ "$1" = prefix ]; then
  printf '%s\n' "$NPM_PREFIX"
  exit 0
fi
dest=$NPM_PREFIX
prev=
for arg in "$@"; do
  if [ "$prev" = "--prefix" ]; then
    dest=$arg
  fi
  prev=$arg
done
mkdir -p "$dest/bin"
printf '#!/bin/sh\nexit 0\n' > "$dest/bin/$NPM_BIN"
chmod 755 "$dest/bin/$NPM_BIN"
exit 0
`)
	writeExe(t, filepath.Join(pathDir, "node"), "#!/bin/sh\nexit 0\n")
	writeExe(t, filepath.Join(pathDir, "curl"), "#!/bin/sh\nprintf 'curl %s\n' \"$*\" >> \"$NPM_LOG\"\nexit 1\n")
	return home, pathDir, prefix, log
}

func writeExe(t *testing.T, path, body string) {
	t.Helper()
	testenv.Must(t, os.WriteFile(path, []byte(body), 0o755))
}

func readLog(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	testenv.Must(t, err)
	return string(data)
}

func runUnixNpm(t *testing.T, home, pathDir, prefix, log string) (string, int) {
	t.Helper()
	return runShell(t, unixNpm("gemini", "@google/gemini-cli"), []string{
		"PATH=" + pathDir + ":/usr/bin:/bin",
		"HOME=" + home,
		"NPM_LOG=" + log,
		"NPM_PREFIX=" + prefix,
		"NPM_BIN=gemini",
		"TMPDIR=" + t.TempDir(),
	})
}

func runShell(t *testing.T, script string, env []string, args ...string) (string, int) {
	t.Helper()
	requireDash(t)
	file := filepath.Join(t.TempDir(), "recipe.sh")
	testenv.Must(t, os.WriteFile(file, []byte(script), 0o755))
	return runCommand(t, exec.Command("/bin/dash", append([]string{file}, args...)...), env)
}
