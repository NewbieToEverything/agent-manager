package git

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

// includeRepo commits a .gitignore, with a .worktreeinclude beside it.
func includeRepo(t *testing.T, ignore, include string) (*Driver, string) {
	t.Helper()
	driver, dir := testRepo(t)
	write(t, dir, ".gitignore", ignore)
	write(t, dir, ".worktreeinclude", include)
	commit(t, dir, "seed")
	return driver, dir
}

func writeIn(t *testing.T, dir, name, content string) {
	t.Helper()
	testenv.Must(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755))
	write(t, dir, name, content)
}

func linkIn(t *testing.T, dir, name, target string) {
	t.Helper()
	testenv.Must(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755))
	if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

func exists(t *testing.T, dir, name string) bool {
	t.Helper()
	_, err := os.Stat(filepath.Join(dir, name))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return err == nil
}

func TestAddWorktreeCopiesIncludedFiles(t *testing.T) {
	driver, dir := includeRepo(t,
		".env*\nsecrets/\nnode_modules/\nvendor/\n.claude/\nbcache/\n",
		"# local files\r\n.env*\r\n!.env.skip\r\nsecrets/*.json\r\n/vendor/**/config.json\r\n**/.claude/skills/*.md\r\n[!a]cache/*.json\r\nplain.txt\r\ntracked.txt\r\n")
	write(t, dir, "tracked.txt", "committed")
	// git creates secrets/ in the new worktree for this one, open to everyone.
	writeIn(t, dir, "secrets/README", "committed")
	gitIn(t, dir, "add", "-f", "secrets/README")
	commit(t, dir, "tracked")
	write(t, dir, "tracked.txt", "edited in the main checkout")
	for _, name := range []string{
		".env", ".env.skip", "api/.env", "secrets/key.json", "secrets/note.txt", "vendor/a/config.json",
		"tools/.claude/skills/x.md", "bcache/c.json", "node_modules/pkg/.env", "plain.txt", "other.log",
	} {
		writeIn(t, dir, name, "from main: "+name)
	}
	for name, mode := range map[string]os.FileMode{"secrets/key.json": 0o644, "api/.env": 0o640, "vendor/a/config.json": 0o755} {
		testenv.Must(t, os.Chmod(filepath.Join(dir, name), mode))
	}

	path, branch, err := driver.AddWorktree(dir, "feat", "")
	testenv.Must(t, err)
	for _, name := range []string{".env", "api/.env", "secrets/key.json", "vendor/a/config.json", "tools/.claude/skills/x.md", "bcache/c.json"} {
		got, err := os.ReadFile(filepath.Join(path, name))
		if err != nil || string(got) != "from main: "+name {
			t.Errorf("%s = %q, %v; want the main checkout's copy", name, got, err)
		}
	}
	for _, name := range []string{".env.skip", "secrets/note.txt", "node_modules", "plain.txt", "other.log"} {
		if exists(t, path, name) {
			t.Errorf("%s should not be copied", name)
		}
	}
	if got, err := os.ReadFile(filepath.Join(path, "tracked.txt")); err != nil || string(got) != "committed" {
		t.Errorf("tracked.txt = %q, %v; want the branch's version", got, err)
	}
	if runtime.GOOS != "windows" {
		for name, want := range map[string]os.FileMode{"secrets/key.json": 0o600, "api/.env": 0o600, "vendor/a/config.json": 0o700} {
			info, err := os.Stat(filepath.Join(path, name))
			testenv.Must(t, err)
			if info.Mode().Perm() != want {
				t.Errorf("%s mode = %v, want %v", name, info.Mode().Perm(), want)
			}
		}
	}

	nested, _, err := driver.AddWorktree(path, "nested", "")
	testenv.Must(t, err)
	if !exists(t, nested, "secrets/key.json") {
		t.Error("a worktree made from a worktree should copy from the main checkout")
	}

	removed, err := driver.RemoveWorktreeIfClean(dir, path, branch, "")
	if err != nil || !removed {
		t.Errorf("copied files should not keep a worktree from being removed: removed=%v err=%v", removed, err)
	}
}

func TestAddWorktreeWithEmptyIncludeCopiesNothing(t *testing.T) {
	driver, dir := includeRepo(t, ".env\n", "")
	write(t, dir, ".env", "secret")
	path, _, err := driver.AddWorktree(dir, "feat", "")
	testenv.Must(t, err)
	if exists(t, path, ".env") {
		t.Fatal("an empty .worktreeinclude should copy nothing")
	}
}

// The base can lack an ignore rule the main checkout's branch added.
func TestAddWorktreeSkipsFilesTheNewWorktreeWouldTrack(t *testing.T) {
	driver, dir := testRepo(t)
	write(t, dir, "a.txt", "x")
	commit(t, dir, "seed")
	gitIn(t, dir, "checkout", "-q", "-b", "topic")
	write(t, dir, ".gitignore", ".env\n")
	write(t, dir, ".worktreeinclude", ".env\n")
	commit(t, dir, "ignore .env")
	write(t, dir, ".env", "secret")

	path, _, err := driver.AddWorktree(dir, "feat", "main")
	testenv.Must(t, err)
	if exists(t, path, ".env") {
		t.Fatal(".env would show as untracked in the new worktree, so it should not be copied")
	}
}

// git check-ignore refuses its whole list over one path beyond a symlink.
func TestAddWorktreeSkipsFilesBehindASymlinkTheBaseTracks(t *testing.T) {
	driver, dir := includeRepo(t, ".env\n", ".env\n")
	writeIn(t, dir, "real/a.txt", "x")
	if err := os.Symlink("real", filepath.Join(dir, "cfg")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	commit(t, dir, "cfg is a symlink")
	gitIn(t, dir, "checkout", "-q", "-b", "topic")
	testenv.Must(t, os.Remove(filepath.Join(dir, "cfg")))
	writeIn(t, dir, "cfg/a.txt", "x")
	commit(t, dir, "cfg is a directory")
	write(t, dir, ".env", "secret")
	writeIn(t, dir, "cfg/.env", "secret")

	path, _, err := driver.AddWorktree(dir, "feat", "main")
	testenv.Must(t, err)
	if !exists(t, path, ".env") {
		t.Error("one file behind a symlink should not keep the others from being copied")
	}
	if exists(t, path, "real/.env") {
		t.Error("a copy should not be written through a symlink")
	}
}

// git check-ignore refuses its whole list over one path in a submodule, and
// no directory can be made where the base has a file.
func TestAddWorktreeSkipsFilesBehindAFileOrSubmoduleTheBaseTracks(t *testing.T) {
	for _, tracked := range []string{"file", "submodule"} {
		t.Run(tracked, func(t *testing.T) {
			driver, dir := includeRepo(t, ".env\n", ".env\n")
			if tracked == "file" {
				write(t, dir, "cfg", "x")
				gitIn(t, dir, "add", "cfg")
			} else {
				gitIn(t, dir, "update-index", "--add", "--cacheinfo", submoduleMode+","+strings.Repeat("1", 40)+",cfg")
			}
			gitIn(t, dir, "commit", "-m", "cfg is a "+tracked)
			gitIn(t, dir, "checkout", "-q", "-b", "topic")
			gitIn(t, dir, "rm", "-q", "--cached", "cfg")
			testenv.Must(t, os.RemoveAll(filepath.Join(dir, "cfg")))
			writeIn(t, dir, "cfg/a.txt", "x")
			commit(t, dir, "cfg is a directory")
			write(t, dir, ".env", "secret")
			writeIn(t, dir, "cfg/.env", "secret")

			path, _, err := driver.AddWorktree(dir, "feat", "main")
			testenv.Must(t, err)
			if !exists(t, path, ".env") {
				t.Errorf("one file behind a %s should not keep the others from being copied", tracked)
			}
			if _, err := os.Stat(filepath.Join(path, "cfg", ".env")); err == nil {
				t.Errorf("a copy should not be written into a %s", tracked)
			}
		})
	}
}

// npm links node_modules/.bin into packages, and pnpm links every package too.
func TestAddWorktreeRecreatesLinksInsideTheCheckout(t *testing.T) {
	driver, dir := includeRepo(t, "node_modules/\n", "node_modules/\n")
	writeIn(t, dir, "packages/app/main", "tracked")
	commit(t, dir, "workspace package")
	tool, dep := "node_modules/.pnpm/tool@1/node_modules/", "node_modules/.pnpm/dep@2/node_modules/"
	writeIn(t, dir, tool+"tool/bin/run", "tool")
	writeIn(t, dir, dep+"dep/main", "dep")
	links := map[string]string{
		"node_modules/.bin/run": "../tool/bin/run",
		"node_modules/tool":     ".pnpm/tool@1/node_modules/tool",
		"node_modules/app":      "../packages/app",
		tool + "dep":            "../../dep@2/node_modules/dep",
	}
	for name, target := range links {
		linkIn(t, dir, name, target)
	}

	path, _, err := driver.AddWorktree(dir, "feat", "")
	testenv.Must(t, err)
	for name, want := range links {
		if got, err := os.Readlink(filepath.Join(path, name)); err != nil || got != filepath.FromSlash(want) {
			t.Errorf("%s -> %q, %v; want a link to %s", name, got, err, want)
		}
	}
	for name, want := range map[string]string{"node_modules/.bin/run": "tool", "node_modules/app/main": "tracked", tool + "dep/main": "dep"} {
		if got, err := os.ReadFile(filepath.Join(path, name)); err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", name, got, err, want)
		}
	}
}

func TestAddWorktreeCopiesWhatOtherLinksLeadTo(t *testing.T) {
	driver, dir := includeRepo(t, ".env*\nunlisted/\n", ".env*\n")
	outside := filepath.Dir(dir)
	shared := filepath.Join(outside, "shared")
	writeIn(t, shared, ".env", "shared")
	write(t, outside, "secret", "outside")
	write(t, dir, "secret", "tracked")
	linkIn(t, dir, "tracked", shared)
	commit(t, dir, "a link that leads outside")
	writeIn(t, dir, "unlisted/secret", "unlisted")

	type link struct{ target, content string }
	copied := map[string]link{
		".env":                {"../shared/.env", "shared"},
		".env.absolute":       {filepath.Join(shared, ".env"), "shared"},
		".env.through-a-link": {"tracked/.env", "shared"},
		".env.unlisted":       {"unlisted/secret", "unlisted"},
		".env.d/unlisted":     {"../unlisted/secret", "unlisted"},
	}
	if runtime.GOOS != "windows" {
		// Windows drops "tracked/.." by name, which leaves the tracked file.
		copied[".env.beside-a-link"] = link{"tracked/../secret", "outside"}
	}
	leftOut := map[string]string{
		".env.dangling":          "missing",
		".env.directory":         "unlisted",
		"alone/.env":             "../unlisted",
		".env.outside-directory": "../shared",
	}
	linkedToCopies := map[string]string{
		".env.a": ".env.absolute", ".env.b": ".env.unlisted", ".env.c": ".env.d", ".env.local": ".env",
	}
	for name, link := range copied {
		linkIn(t, dir, name, link.target)
	}
	for name, target := range leftOut {
		linkIn(t, dir, name, target)
	}
	for name, target := range linkedToCopies {
		linkIn(t, dir, name, target)
	}

	path, _, err := driver.AddWorktree(dir, "feat", "")
	testenv.Must(t, err)
	for name, want := range copied {
		info, err := os.Lstat(filepath.Join(path, name))
		testenv.Must(t, err)
		got, err := os.ReadFile(filepath.Join(path, name))
		if err != nil || string(got) != want.content || !info.Mode().IsRegular() {
			t.Errorf("%s is %v holding %q, %v; want a file holding %q", name, info.Mode(), got, err, want.content)
		}
	}
	for name := range leftOut {
		if _, err := os.Lstat(filepath.Join(path, name)); !os.IsNotExist(err) {
			t.Errorf("%s should be left out, got %v", name, err)
		}
	}
	if exists(t, path, "alone") {
		t.Error("a link that is left out should not leave its directory behind")
	}
	for name, want := range linkedToCopies {
		if got, err := os.Readlink(filepath.Join(path, name)); err != nil || got != want {
			t.Errorf("%s -> %q, %v; want a link to the copied %s", name, got, err, want)
		}
	}
}

// Where a link leads is read in the main checkout, whose branch can differ from the base.
func TestAddWorktreeDoesNotLinkToWhatOnlyTheBaseHas(t *testing.T) {
	driver, dir := includeRepo(t, ".env*\n", ".env*\n")
	outside := filepath.Dir(dir)
	writeIn(t, outside, "shared/dev.env", "outside")
	write(t, outside, "secret", "outside")
	for _, name := range []string{"config/dev.env", "config/old.env", "settings", "secret"} {
		writeIn(t, dir, name, "base")
	}
	linkIn(t, dir, "alias", filepath.Join(outside, "shared"))
	commit(t, dir, "base")
	gitIn(t, dir, "checkout", "-q", "-b", "topic")
	gitIn(t, dir, "rm", "-q", "-r", "config", "settings", "alias")
	linkIn(t, dir, "config", "../shared")
	linkIn(t, dir, "settings", "../shared/dev.env")
	writeIn(t, dir, "topic/secret", "topic")
	writeIn(t, dir, "topic/dir/a.txt", "x")
	linkIn(t, dir, "alias", "topic/dir")
	commit(t, dir, "topic")

	type link struct{ target, content string }
	links := map[string]link{".env": {"config/dev.env", "outside"}, ".env.settings": {"settings", "outside"}}
	if runtime.GOOS != "windows" {
		// Windows drops the symlink before a ".." by name, which leaves the tracked file.
		links[".env.secret"] = link{"config/../secret", "outside"}
		links[".env.topic"] = link{"alias/../secret", "topic"}
	}
	for name, link := range links {
		linkIn(t, dir, name, link.target)
	}
	linkIn(t, dir, ".env.old", "config/old.env")

	path, _, err := driver.AddWorktree(dir, "feat", "main")
	testenv.Must(t, err)
	for name, want := range links {
		if got, err := os.ReadFile(filepath.Join(path, name)); err != nil || string(got) != want.content {
			t.Errorf("%s = %q, %v; want %q, which it leads to in the main checkout", name, got, err, want.content)
		}
	}
	if exists(t, path, ".env.old") {
		t.Error("a link that dangles in the main checkout should be left out")
	}
}

func TestAddWorktreeKeepsWhatAHookPutInALinksPlace(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	driver, dir := includeRepo(t, ".env*\n", ".env*\n")
	write(t, dir, ".env", "secret")
	linkIn(t, dir, ".env.local", ".env")
	hooks := t.TempDir()
	testenv.Must(t, os.WriteFile(filepath.Join(hooks, "post-checkout"), []byte("#!/bin/sh\nprintf hook > .env.local\n"), 0o755))
	gitIn(t, dir, "config", "core.hooksPath", hooks)

	path, _, err := driver.AddWorktree(dir, "feat", "")
	testenv.Must(t, err)
	for name, want := range map[string]string{".env": "secret", ".env.local": "hook"} {
		if got, err := os.ReadFile(filepath.Join(path, name)); err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", name, got, err, want)
		}
	}
}

func TestAddWorktreeReportsLinksThatLeadToEachOther(t *testing.T) {
	driver, dir := includeRepo(t, ".env*\n", ".env*\n")
	linkIn(t, dir, ".env", ".env.local")
	linkIn(t, dir, ".env.local", ".env")
	if _, _, err := driver.AddWorktree(dir, "feat", ""); err == nil || !strings.Contains(err.Error(), "copy .env listed in .worktreeinclude") {
		t.Fatalf("err = %v, want one that names .env", err)
	}
}

func TestAddWorktreeFromBareRepoWithoutMainCheckout(t *testing.T) {
	driver, dir := includeRepo(t, ".env\n", ".env\n")
	bare := filepath.Join(t.TempDir(), "repo.git")
	gitIn(t, dir, "clone", "-q", "--bare", dir, bare)
	checkout := filepath.Join(t.TempDir(), "checkout")
	gitIn(t, bare, "worktree", "add", "-q", checkout, "main")
	write(t, checkout, ".env", "secret")

	path, _, err := driver.AddWorktree(checkout, "feat", "")
	testenv.Must(t, err)
	if !exists(t, path, ".env") {
		t.Fatal("a bare repo has no main checkout, so the session's own should be used")
	}
}

func TestAddWorktreeRollsBackWhenIncludedFileCannotBeCopied(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs file permissions that deny the owner")
	}
	driver, dir := includeRepo(t, ".env\n", ".env\n")
	write(t, dir, ".env", "secret")
	testenv.Must(t, os.Chmod(filepath.Join(dir, ".env"), 0))

	_, _, err := driver.AddWorktree(dir, "feat", "")
	if err == nil || !strings.Contains(err.Error(), ".worktreeinclude") {
		t.Fatalf("err = %v, want one that names .worktreeinclude", err)
	}
	wantPath, branch := worktreePlacement(dir, "feat")
	if _, statErr := os.Stat(wantPath); !os.IsNotExist(statErr) {
		t.Fatalf("worktree left behind at %s", wantPath)
	}
	if _, err := driver.run(dir, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch); err == nil {
		t.Fatal("branch left behind")
	}
}
