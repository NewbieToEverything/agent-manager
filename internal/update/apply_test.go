package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func releaseArchive(t *testing.T, binary []byte) []byte {
	t.Helper()
	return archiveWith(t, binaryName, 0o755, binary)
}

// archiveWith builds a one-entry release archive in this platform's format.
func archiveWith(t *testing.T, name string, mode int64, body []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	if archiveExt == ".zip" {
		archive := zip.NewWriter(&buf)
		entry, err := archive.Create(name)
		testenv.Must(t, err)
		if _, err := entry.Write(body); err != nil {
			t.Fatal(err)
		}
		testenv.Must(t, archive.Close())
		return buf.Bytes()
	}
	zipper := gzip.NewWriter(&buf)
	archive := tar.NewWriter(zipper)
	testenv.Must(t, archive.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(body)), Typeflag: tar.TypeReg}))
	if _, err := archive.Write(body); err != nil {
		t.Fatal(err)
	}
	testenv.Must(t, archive.Close())
	testenv.Must(t, zipper.Close())
	return buf.Bytes()
}

func serveRelease(t *testing.T, tag string, archive []byte, sum string) {
	t.Helper()
	asset := fmt.Sprintf("agent-manager_%s_%s_%s%s", strings.TrimPrefix(tag, "v"), runtime.GOOS, runtime.GOARCH, archiveExt)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/" + tag + "/checksums.txt":
			fmt.Fprintf(w, "%s  %s\n", sum, asset)
		case "/" + tag + "/" + asset:
			w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	orig := downloadBase
	downloadBase = server.URL
	t.Cleanup(func() { downloadBase = orig })
	stubProvenance(t, nil)
}

func stubProvenance(t *testing.T, result error) {
	t.Helper()
	orig := checkProvenance
	checkProvenance = func(context.Context, string, string, string) error { return result }
	t.Cleanup(func() { checkProvenance = orig })
}

func TestHomebrewManaged(t *testing.T) {
	cases := []struct {
		label  string
		source string
		path   string
		want   bool
	}{
		{"buildSource Homebrew", "Homebrew", "/usr/local/bin/agent-manager", true},
		{"other buildSource", "binaryBuild", "/usr/local/bin/agent-manager", false},
		{"cellar path", "", "/opt/homebrew/Cellar/agent-manager/0.18.0/bin/agent-manager", true},
		{"caskroom path", "", "/opt/homebrew/Caskroom/agent-manager/0.18.0/agent-manager", true},
		{"opt path", "", "/opt/homebrew/opt/agent-manager/bin/agent-manager", true},
		{"linuxbrew opt", "", "/home/linuxbrew/.linuxbrew/opt/agent-manager/bin/agent-manager", true},
		{"manual /opt install", "", "/opt/agent-manager/bin/agent-manager", false},
		{"manual /opt flat install", "", "/opt/agent-manager/agent-manager", false},
		{"linuxbrew cellar", "", "/home/linuxbrew/.linuxbrew/Cellar/agent-manager/0.18.0/bin/agent-manager", true},
		{"local bin", "", "/home/user/.local/bin/agent-manager", false},
		{"gopath bin", "", "/home/user/go/bin/agent-manager", false},
		{"caskroom name only", "", "/Users/me/notes/Caskroom-guide/agent-manager", false},
		{"caskroom other package", "", "/opt/homebrew/Caskroom/other-app/1.0.0/other-app", false},
		{"empty source ordinary path", "", "/usr/local/bin/agent-manager", false},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			if got := homebrewManaged(tc.source, tc.path); got != tc.want {
				t.Fatalf("homebrewManaged(%q, %q) = %v, want %v", tc.source, tc.path, got, tc.want)
			}
		})
	}
}

func TestHomebrewManagedFollowsSymlink(t *testing.T) {
	dir := t.TempDir()
	cellar := filepath.Join(dir, "Cellar", "agent-manager", "0.18.0", "bin")
	testenv.Must(t, os.MkdirAll(cellar, 0o755))
	realBinary := filepath.Join(cellar, "agent-manager")
	testenv.Must(t, os.WriteFile(realBinary, []byte("brew build"), 0o755))
	link := filepath.Join(dir, "bin", "agent-manager")
	testenv.Must(t, os.MkdirAll(filepath.Dir(link), 0o755))
	testenv.Must(t, os.Symlink(realBinary, link))
	if !homebrewManaged("", link) {
		t.Fatal("symlink into Cellar/agent-manager should be managed")
	}
}

func TestApplyAdviceFollowsTheCask(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "Caskroom", "agent-manager", "0.37.0", "agent-manager")
	testenv.Must(t, os.MkdirAll(filepath.Dir(target), 0o755))
	testenv.Must(t, os.WriteFile(target, []byte("old build"), 0o755))
	err := Apply(context.Background(), "v9.9.9", target)
	if !errors.Is(err, errHomebrewManaged) {
		t.Fatalf("want errHomebrewManaged, got %v", err)
	}
	if !strings.Contains(err.Error(), "brew upgrade --cask yoanwai/tap/agent-manager") {
		t.Fatalf("a cask install should be told to upgrade the cask, got %v", err)
	}
}

func TestApplyRejectsHomebrew(t *testing.T) {
	orig := buildSource
	buildSource = "Homebrew"
	t.Cleanup(func() { buildSource = orig })

	target := filepath.Join(t.TempDir(), "agent-manager")
	testenv.Must(t, os.WriteFile(target, []byte("old build"), 0o755))
	err := Apply(context.Background(), "v9.9.9", target)
	if !errors.Is(err, errHomebrewManaged) {
		t.Fatalf("want errHomebrewManaged, got %v", err)
	}
	if !strings.Contains(err.Error(), "brew upgrade agent-manager") {
		t.Fatalf("error should name the brew upgrade command, got %v", err)
	}
	untouched, readErr := os.ReadFile(target)
	if readErr != nil || string(untouched) != "old build" {
		t.Fatalf("binary must stay untouched, got %q err %v", untouched, readErr)
	}
}

func TestApplySwapsBinary(t *testing.T) {
	newBinary := []byte("new build bytes")
	archive := releaseArchive(t, newBinary)
	digest := sha256.Sum256(archive)
	serveRelease(t, "v9.9.9", archive, hex.EncodeToString(digest[:]))

	target := filepath.Join(t.TempDir(), "agent-manager")
	testenv.Must(t, os.WriteFile(target, []byte("old build"), 0o755))
	if err := Apply(context.Background(), "v9.9.9", target); err != nil {
		t.Fatalf("apply: %v", err)
	}
	swapped, err := os.ReadFile(target)
	testenv.Must(t, err)
	if !bytes.Equal(swapped, newBinary) {
		t.Fatalf("binary not swapped, got %q", swapped)
	}
	if runtime.GOOS == "windows" {
		return
	}
	info, err := os.Stat(target)
	testenv.Must(t, err)
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("swapped binary mode = %v", info.Mode().Perm())
	}
}

func TestApplyFollowsSymlink(t *testing.T) {
	newBinary := []byte("new build bytes")
	archive := releaseArchive(t, newBinary)
	digest := sha256.Sum256(archive)
	serveRelease(t, "v9.9.9", archive, hex.EncodeToString(digest[:]))

	dir := t.TempDir()
	target := filepath.Join(dir, "real-binary")
	testenv.Must(t, os.WriteFile(target, []byte("old build"), 0o755))
	link := filepath.Join(dir, "agent-manager")
	testenv.Must(t, os.Symlink(target, link))
	if err := Apply(context.Background(), "v9.9.9", link); err != nil {
		t.Fatalf("apply: %v", err)
	}
	swapped, err := os.ReadFile(target)
	testenv.Must(t, err)
	if !bytes.Equal(swapped, newBinary) {
		t.Fatal("symlink target should hold the new build")
	}
	wantTarget, err := filepath.EvalSymlinks(target)
	testenv.Must(t, err)
	if resolved, err := filepath.EvalSymlinks(link); err != nil || resolved != wantTarget {
		t.Fatalf("link should survive the swap, resolved %q err %v", resolved, err)
	}
}

func TestApplyRejectsChecksumMismatch(t *testing.T) {
	archive := releaseArchive(t, []byte("new build bytes"))
	serveRelease(t, "v9.9.9", archive, strings.Repeat("0", 64))

	target := filepath.Join(t.TempDir(), "agent-manager")
	testenv.Must(t, os.WriteFile(target, []byte("old build"), 0o755))
	err := Apply(context.Background(), "v9.9.9", target)
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("want checksum mismatch, got %v", err)
	}
	untouched, readErr := os.ReadFile(target)
	if readErr != nil || string(untouched) != "old build" {
		t.Fatalf("binary must stay untouched on mismatch, got %q err %v", untouched, readErr)
	}
}

func TestApplyRejectsArchiveWithoutBinary(t *testing.T) {
	archive := archiveWith(t, "README.md", 0o644, []byte("hi"))
	digest := sha256.Sum256(archive)
	serveRelease(t, "v9.9.9", archive, hex.EncodeToString(digest[:]))

	target := filepath.Join(t.TempDir(), "agent-manager")
	testenv.Must(t, os.WriteFile(target, []byte("old build"), 0o755))
	err := Apply(context.Background(), "v9.9.9", target)
	if err == nil || !strings.Contains(err.Error(), "no agent-manager binary") {
		t.Fatalf("want missing-binary error, got %v", err)
	}
}

func TestApplyRejectsMissingProvenance(t *testing.T) {
	archive := releaseArchive(t, []byte("new build bytes"))
	digest := sha256.Sum256(archive)
	serveRelease(t, "v9.9.9", archive, hex.EncodeToString(digest[:]))
	stubProvenance(t, errors.New("update: no build provenance published for v9.9.9"))

	target := filepath.Join(t.TempDir(), "agent-manager")
	testenv.Must(t, os.WriteFile(target, []byte("old build"), 0o755))
	err := Apply(context.Background(), "v9.9.9", target)
	if err == nil || !strings.Contains(err.Error(), "no build provenance") {
		t.Fatalf("want the provenance error, got %v", err)
	}
	untouched, readErr := os.ReadFile(target)
	if readErr != nil || string(untouched) != "old build" {
		t.Fatalf("binary must stay untouched without provenance, got %q err %v", untouched, readErr)
	}
}

var errHeld = errors.New("held by another process")

func renameFailing(times int, failure error) func(from, to string) error {
	return func(from, to string) error {
		if times > 0 {
			times--
			return failure
		}
		return os.Rename(from, to)
	}
}

func renameFixture(t *testing.T) (from, to string) {
	t.Helper()
	dir := t.TempDir()
	from = filepath.Join(dir, "staged")
	testenv.Must(t, os.WriteFile(from, []byte("new"), 0o644))
	return from, filepath.Join(dir, "target")
}

func TestRenameRetryingOutlastsATransientHold(t *testing.T) {
	from, to := renameFixture(t)
	var waited time.Duration
	rename := renameRetrying(renameFailing(2, errHeld), func(delay time.Duration) { waited += delay }, isHeld)
	if err := rename(from, to); err != nil {
		t.Fatalf("rename after a short hold: %v", err)
	}
	if got, err := os.ReadFile(to); err != nil || string(got) != "new" {
		t.Fatalf("target = %q, %v, want the renamed file", got, err)
	}
	if waited == 0 {
		t.Fatal("a held file was renamed again without waiting")
	}
}

func TestRenameRetryingGivesUpOnAPersistentHold(t *testing.T) {
	from, to := renameFixture(t)
	attempts := 0
	rename := func(string, string) error {
		attempts++
		return errHeld
	}
	var waited time.Duration
	err := renameRetrying(rename, func(delay time.Duration) { waited += delay }, isHeld)(from, to)
	if !errors.Is(err, errHeld) {
		t.Fatalf("err = %v, want the hold reported", err)
	}
	if attempts != renameAttempts {
		t.Fatalf("attempts = %d, want %d", attempts, renameAttempts)
	}
	if waited >= time.Second {
		t.Fatalf("waited %v before giving up, want under a second", waited)
	}
	if _, err := os.Stat(from); err != nil {
		t.Fatalf("source should stay in place: %v", err)
	}
}

func TestRenameRetryingReportsOtherErrorsAtOnce(t *testing.T) {
	from, to := renameFixture(t)
	denied := errors.New("access denied")
	slept := false
	err := renameRetrying(renameFailing(1, denied), func(time.Duration) { slept = true }, isHeld)(from, to)
	if !errors.Is(err, denied) {
		t.Fatalf("err = %v, want the first error", err)
	}
	if slept {
		t.Fatal("an error that is not a hold was retried")
	}
	if _, err := os.Stat(to); !os.IsNotExist(err) {
		t.Fatalf("target should not exist after the refused rename: %v", err)
	}
}

func isHeld(err error) bool {
	return errors.Is(err, errHeld)
}
