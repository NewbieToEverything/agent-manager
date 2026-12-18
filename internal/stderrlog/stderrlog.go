// Package stderrlog keeps the process's stderr off the screen while the TUI
// draws on it.
package stderrlog

import (
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"sync"
	"time"
)

const (
	// FileName is the log's name in the profile directory.
	FileName = "stderr.log"
	limit    = 256 << 10
)

var trimEvery = time.Minute

// Redirect appends the process's stderr to the file at path until restore is
// called, and returns the terminal stderr pointed at. It moves the descriptor
// itself: on macOS libmalloc writes to it in a forked child before exec, where
// no exec.Cmd field reaches. A fatal runtime error goes to the terminal too.
func Redirect(path string) (terminal *os.File, restore func() error, err error) {
	logFile, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return nil, nil, err
	}
	trim(logFile)
	terminal, putBack, err := swap(logFile)
	if err != nil {
		return nil, nil, errors.Join(err, logFile.Close())
	}
	if err := debug.SetCrashOutput(terminal, debug.CrashOptions{}); err != nil {
		return nil, nil, errors.Join(err, putBack(), logFile.Close())
	}

	stop := make(chan struct{})
	var trimming sync.WaitGroup
	trimming.Go(func() {
		ticker := time.NewTicker(trimEvery)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				trim(logFile)
			}
		}
	})
	return terminal, func() error {
		close(stop)
		trimming.Wait()
		return errors.Join(debug.SetCrashOutput(nil, debug.CrashOptions{}), putBack(), logFile.Close())
	}, nil
}

// trim restarts a log past the limit. It truncates by path because Windows
// refuses to truncate through an append-only handle.
func trim(logFile *os.File) {
	info, err := logFile.Stat()
	if err == nil && info.Size() > limit {
		err = os.Truncate(logFile.Name(), 0)
	}
	if err != nil {
		fmt.Fprintln(logFile, "agent-manager: trim the stderr log:", err)
	}
}
