package atomicfile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestWriteFileCreatesAndReplacesAtomically(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "cache.json")
	testenv.Must(t, WriteFile(path, []byte("first"), 0o640))
	testenv.Must(t, WriteFile(path, []byte("second"), 0o640))
	raw, err := os.ReadFile(path)
	testenv.Must(t, err)
	if string(raw) != "second" {
		t.Fatalf("content = %q", raw)
	}
	if runtime.GOOS == "windows" {
		return // Windows has no Unix permission bits to assert.
	}
	info, err := os.Stat(path)
	testenv.Must(t, err)
	if got := info.Mode().Perm(); got != 0o640 {
		t.Fatalf("permissions = %o", got)
	}
}

func TestWriteFileRejectsAParentThatIsAFile(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "not-a-directory")
	testenv.Must(t, os.WriteFile(blocker, []byte("keep"), 0o644))
	path := filepath.Join(blocker, "cache.json")
	if err := WriteFile(path, []byte("content"), 0o600); err == nil {
		t.Fatal("WriteFile succeeded through a parent that is a file")
	}
	data, err := os.ReadFile(blocker)
	testenv.Must(t, err)
	if string(data) != "keep" {
		t.Fatalf("blocking file changed to %q", data)
	}
}

func TestWriteFileRejectsAReadOnlyDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	if runtime.GOOS == "windows" {
		t.Skip("chmod cannot deny writes on Windows")
	}
	dir := filepath.Join(t.TempDir(), "read-only")
	testenv.Must(t, os.Mkdir(dir, 0o500))
	t.Cleanup(func() {
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Errorf("restore directory permissions: %v", err)
		}
	})
	path := filepath.Join(dir, "cache.json")
	if err := WriteFile(path, []byte("content"), 0o600); err == nil {
		t.Fatal("WriteFile succeeded in a read-only directory")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("destination exists after failed write: %v", err)
	}
}

func TestWriteFileRemovesAStagingFileAfterFailure(t *testing.T) {
	for _, tc := range []struct {
		name           string
		reopenReadOnly bool
	}{
		{name: "chmod"},
		{name: "write", reopenReadOnly: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "cache.json")
			createTemp := func(dir, pattern string) (*os.File, error) {
				file, err := os.CreateTemp(dir, pattern)
				if err != nil {
					return nil, err
				}
				name := file.Name()
				if err := file.Close(); err != nil {
					return nil, err
				}
				if tc.reopenReadOnly {
					return os.Open(name)
				}
				return file, nil
			}
			if err := writeFile(path, []byte("content"), 0o600, createTemp, os.Rename); err == nil {
				t.Fatal("writeFile succeeded after the staging operation failed")
			}
			entries, err := os.ReadDir(dir)
			testenv.Must(t, err)
			if len(entries) != 0 {
				names := make([]string, len(entries))
				for i, entry := range entries {
					names[i] = entry.Name()
				}
				t.Fatalf("failed write left files behind: %v", names)
			}
		})
	}
}

// WriteIfChanged is what keeps concurrent launches from rewriting a generated
// file a reader is looking at, so an unchanged write must not touch the file.
func TestCreateFileKeepsAFileAlreadyThere(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hooks.toml")
	testenv.Must(t, CreateFile(path, []byte("first"), 0o600))
	if err := CreateFile(path, []byte("second"), 0o600); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("second create = %v, want fs.ErrExist", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != "first" {
		t.Fatalf("content = %q, %v", raw, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries = %v, %v, want only the file", entries, err)
	}
}

func TestWriteIfChangedLeavesAnIdenticalFileAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "cache.json")
	testenv.Must(t, WriteIfChanged(path, []byte("same"), 0o640))
	before, err := os.Stat(path)
	testenv.Must(t, err)
	time.Sleep(10 * time.Millisecond)
	testenv.Must(t, WriteIfChanged(path, []byte("same"), 0o640))
	after, err := os.Stat(path)
	testenv.Must(t, err)
	if !before.ModTime().Equal(after.ModTime()) {
		t.Fatalf("an identical write rewrote the file: %v -> %v", before.ModTime(), after.ModTime())
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "same" {
		t.Fatalf("content = %q, err = %v", got, err)
	}
}

func TestWriteIfChangedRewritesChangedContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache.json")
	testenv.Must(t, WriteIfChanged(path, []byte("first"), 0o640))
	testenv.Must(t, WriteIfChanged(path, []byte("second"), 0o640))
	if got, err := os.ReadFile(path); err != nil || string(got) != "second" {
		t.Fatalf("content = %q, err = %v", got, err)
	}
}
