package wsl

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var mountPointEscapes = strings.NewReplacer(`\`, `\134`, " ", `\040`, "\t", `\011`, "\n", `\012`)

func withoutPath(t *testing.T) {
	t.Helper()
	original := lookPath
	lookPath = func(string) (string, error) { return "", errors.New("not on PATH") }
	t.Cleanup(func() { lookPath = original })
}

func windowsDrive(t *testing.T, binary string) string {
	t.Helper()
	drive := t.TempDir()
	system := filepath.Join(drive, "Windows", "System32")
	if err := os.MkdirAll(system, 0o755); err != nil {
		t.Fatal(err)
	}
	if binary != "" {
		if err := os.WriteFile(filepath.Join(system, binary), nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return drive
}

func driveLine(point string) string {
	return `56 24 0:52 / ` + mountPointEscapes.Replace(point) + ` rw,noatime - 9p C:\134 rw,dirsync,aname=drvfs;path=C:\;uid=1000;gid=1000`
}

func TestSystemBinaryPrefersPath(t *testing.T) {
	original := lookPath
	lookPath = func(name string) (string, error) { return "/mnt/c/WINDOWS/system32/" + name, nil }
	t.Cleanup(func() { lookPath = original })
	mountInfo(t, rootMount)
	got, ok := SystemBinary("rundll32.exe")
	if !ok || got != "/mnt/c/WINDOWS/system32/rundll32.exe" {
		t.Fatalf("SystemBinary = %q, %v", got, ok)
	}
}

func TestSystemBinaryFindsTheDriveWithoutPath(t *testing.T) {
	withoutPath(t)
	drive := windowsDrive(t, "rundll32.exe")
	mountInfo(t, rootMount, driveLine(drive))
	got, ok := SystemBinary("rundll32.exe")
	want := filepath.Join(drive, "Windows", "System32", "rundll32.exe")
	if !ok || filepath.Clean(got) != want {
		t.Fatalf("SystemBinary = %q, %v; want %q", got, ok, want)
	}
}

func TestSystemBinaryIgnoresLinuxMounts(t *testing.T) {
	withoutPath(t)
	drive := windowsDrive(t, "rundll32.exe")
	mountInfo(t, rootMount, `60 24 0:60 / `+mountPointEscapes.Replace(drive)+` rw,relatime - ext4 /dev/sdd rw`)
	if got, ok := SystemBinary("rundll32.exe"); ok {
		t.Fatalf("SystemBinary = %q on a Linux mount", got)
	}
}

func TestSystemBinaryMissingOnTheDrive(t *testing.T) {
	withoutPath(t)
	drive := windowsDrive(t, "")
	mountInfo(t, rootMount, driveLine(drive))
	if got, ok := SystemBinary("rundll32.exe"); ok {
		t.Fatalf("SystemBinary = %q with no binary", got)
	}
}
