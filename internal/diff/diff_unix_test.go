//go:build unix

package diff

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/YoanWai/agent-manager/internal/git"
	"golang.org/x/sys/unix"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestBuildSetSkipsUntrackedSpecialFiles(t *testing.T) {
	driver, dir := testRepo(t)
	write(t, dir, "tracked.go", "package a\n")
	commit(t, dir, "init")
	write(t, dir, "regular.go", "package a\n")
	testenv.Must(t, unix.Mkfifo(filepath.Join(dir, "blocked.pipe"), 0o600))
	outside := filepath.Join(t.TempDir(), "outside.go")
	testenv.Must(t, os.WriteFile(outside, []byte("package outside\n"), 0o644))
	testenv.Must(t, os.Symlink(outside, filepath.Join(dir, "escape.go")))

	set, err := BuildSet(driver, dir, git.ScopeUncommitted, "", "")
	testenv.Must(t, err)
	if len(set.Files) != 1 || set.Files[0].File.Path != "regular.go" {
		t.Fatalf("files = %+v, want only regular.go", set.Files)
	}
}
