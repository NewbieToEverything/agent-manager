package stderrlog

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

const pathEnv, modeEnv = "STDERRLOG_TEST_PATH", "STDERRLOG_TEST_MODE"

// The process's stderr is moved, so each case runs in a child of its own.
func TestMain(m *testing.M) {
	if mode := os.Getenv(modeEnv); mode != "" {
		runChild(mode, os.Getenv(pathEnv))
	}
	os.Exit(m.Run())
}

func runChild(mode, path string) {
	if mode == "trim" {
		trimEvery = 10 * time.Millisecond
	}
	terminal, restore, err := Redirect(path)
	must(err)
	switch mode {
	case "restore":
		fmt.Fprintln(os.Stderr, "while redirected")
		fmt.Fprintln(terminal, "handed the terminal")
		must(restore())
		fmt.Fprintln(os.Stderr, "after restore")
	case "fatal":
		done := make(chan struct{})
		go func() { panic("background failure") }()
		<-done
	case "trim":
		fmt.Fprint(os.Stderr, strings.Repeat("x", limit+1))
		testenv.WaitFor(5*time.Second, func() bool {
			info, err := os.Stat(path)
			return err == nil && info.Size() == 0
		})
		fmt.Fprint(os.Stderr, "after trim")
		must(restore())
	}
	os.Exit(0)
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func redirected(t *testing.T, mode string) (terminal, logged string, err error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), FileName)
	command := exec.Command(os.Args[0])
	command.Env = append(os.Environ(), modeEnv+"="+mode, pathEnv+"="+path)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	err = command.Run()
	content, readErr := os.ReadFile(path)
	testenv.Must(t, readErr)
	return stderr.String(), string(content), err
}

func TestRedirectLogsUntilRestored(t *testing.T) {
	terminal, logged, err := redirected(t, "restore")
	testenv.Must(t, err)
	if terminal != "handed the terminal\nafter restore\n" || logged != "while redirected\n" {
		t.Fatalf("terminal = %q, log = %q", terminal, logged)
	}
}

func TestFatalErrorReachesTheTerminalAndTheLog(t *testing.T) {
	terminal, logged, err := redirected(t, "fatal")
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 {
		t.Fatalf("exit = %v, want status 2", err)
	}
	for name, output := range map[string]string{"terminal": terminal, "log": logged} {
		if !strings.Contains(output, "panic: background failure") || !strings.Contains(output, "goroutine ") {
			t.Errorf("%s misses the trace: %q", name, output)
		}
	}
}

func TestLogRestartsPastItsLimitWhileOpen(t *testing.T) {
	_, logged, err := redirected(t, "trim")
	testenv.Must(t, err)
	if logged != "after trim" {
		t.Fatalf("log holds %d bytes, want only what followed the trim", len(logged))
	}
}
