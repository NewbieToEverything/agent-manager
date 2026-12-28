package wsl

import (
	"os"
	"os/exec"
	"path"
	"strings"
)

var lookPath = exec.LookPath

func SystemBinary(name string) (string, bool) {
	if found, err := lookPath(name); err == nil {
		return found, true
	}
	data, err := os.ReadFile(mountInfoFile)
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(string(data), "\n") {
		drive, ok := mountEntry(line)
		if !ok || !drive.isWindowsDrive() {
			continue
		}
		candidate := path.Join(drive.point, "Windows", "System32", name)
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
			return candidate, true
		}
	}
	return "", false
}
