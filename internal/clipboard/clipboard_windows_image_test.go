package clipboard

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestSaveImageWindowsUsesPowerShellFallbackAndQuotesTheTempPath(t *testing.T) {
	defer restore()()
	goos = "windows"
	dir := filepath.Join(t.TempDir(), "User's Temp")
	testenv.Must(t, os.Mkdir(dir, 0o700))
	t.Setenv("TMP", dir)
	t.Setenv("TMPDIR", dir)
	wantDir := filepath.Join(dir, "agent-manager-pastes")
	var lookups []string
	ps := filepath.Join(t.TempDir(), "pwsh.exe")
	lookPath = func(name string) (string, error) {
		lookups = append(lookups, name)
		if name == "pwsh.exe" {
			return ps, nil
		}
		return "", fs.ErrNotExist
	}

	wantImage := []byte("windows clipboard image")
	var savedPath string
	runCmd = func(name string, args ...string) ([]byte, error) {
		if name != ps || len(args) != 4 || !slices.Equal(args[:3], []string{"-NoProfile", "-NonInteractive", "-Command"}) {
			t.Fatalf("clipboard command = %q %q, want %q with non-interactive PowerShell arguments", name, args, ps)
		}
		entries, err := os.ReadDir(wantDir)
		if err != nil || len(entries) != 1 {
			t.Fatalf("pastes directory before PowerShell: %v, %v", entries, err)
		}
		savedPath = filepath.Join(wantDir, entries[0].Name())
		quotedPath := strings.ReplaceAll(savedPath, "'", "''")
		script := args[3]
		if !strings.Contains(script, "[System.Windows.Forms.Clipboard]::GetImage()") ||
			!strings.Contains(script, "$img.Save('"+quotedPath+"', [System.Drawing.Imaging.ImageFormat]::Png)") {
			t.Fatalf("script did not read the clipboard and save a PNG to %q: %s", quotedPath, script)
		}
		return nil, os.WriteFile(savedPath, wantImage, 0o600)
	}

	path, err := SaveImage()
	if err != nil || path != savedPath || filepath.Ext(path) != ".png" {
		t.Fatalf("SaveImage = %q, %v, want the PowerShell output at %q", path, err, savedPath)
	}
	if want := []string{"powershell.exe", "pwsh.exe"}; !slices.Equal(lookups, want) {
		t.Errorf("PowerShell lookups = %v, want %v", lookups, want)
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, wantImage) {
		t.Fatalf("saved image = %q, %v, want %q", data, err, wantImage)
	}
}

func TestSaveImageWindowsDiscardsIncompleteOutput(t *testing.T) {
	for _, tc := range []struct {
		name    string
		partial bool
	}{
		{name: "success without output"},
		{name: "failure after writing bytes", partial: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer restore()()
			isolateTempDir(t)
			goos = "windows"
			const ps = "powershell.exe"
			lookPath = func(name string) (string, error) {
				if name != ps {
					t.Fatalf("looked up %q despite finding %s", name, ps)
				}
				return ps, nil
			}
			runCmd = func(name string, args ...string) ([]byte, error) {
				if name != ps {
					t.Fatalf("ran %q %q, want %s", name, args, ps)
				}
				if !tc.partial {
					return nil, nil
				}
				entries, err := os.ReadDir(pastesDir())
				if err != nil || len(entries) != 1 {
					t.Fatalf("pastes directory before PowerShell: %v, %v", entries, err)
				}
				testenv.Must(t, os.WriteFile(filepath.Join(pastesDir(), entries[0].Name()), []byte("partial image"), 0o600))
				return nil, errors.New("PowerShell failed saving the image")
			}

			if path, err := SaveImage(); path != "" || !errors.Is(err, ErrNoImage) {
				t.Fatalf("SaveImage = %q, %v, want no path and ErrNoImage", path, err)
			}
			requirePastesDirEmpty(t)
		})
	}
}
