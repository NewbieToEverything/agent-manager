package agentsession

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestEnvCommandRunsTheExecutableOnTheLaunchPath(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	launchBin, managerBin := t.TempDir(), t.TempDir()
	for dir, says := range map[string]string{launchBin: "launch", managerBin: "manager"} {
		testenv.WriteFile(t, filepath.Join(dir, "agent"), "#!/bin/sh\necho "+says+"\n", time.Now())
		testenv.Must(t, os.Chmod(filepath.Join(dir, "agent"), 0o755))
	}
	t.Setenv("PATH", managerBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := Env{"PATH": launchBin}.Command(context.Background(), "agent").Output()
	if err != nil || strings.TrimSpace(string(out)) != "launch" {
		t.Fatalf("command ran %q (%v), want the launch PATH's agent", out, err)
	}
	if out, err := (Env{"PATH": "relative" + string(os.PathListSeparator) + t.TempDir()}).Command(context.Background(), "agent").Output(); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("a launch PATH without agent ran %q (%v), want not found", out, err)
	}
}
