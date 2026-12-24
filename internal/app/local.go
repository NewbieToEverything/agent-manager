package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/execution"
	"github.com/YoanWai/agent-manager/internal/git"
	"github.com/YoanWai/agent-manager/internal/hooks"
	"github.com/YoanWai/agent-manager/internal/lifecyclehook"
	"github.com/YoanWai/agent-manager/internal/notify"
	"github.com/YoanWai/agent-manager/internal/sessioncmd"
	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/store"
	"github.com/YoanWai/agent-manager/internal/tmux"
)

type Local struct {
	ProfileDir string
	Runtime    sessioncmd.Runtime
	Engine     *status.Engine
	Backend    *sessioncmd.Backend
	Lifecycle  *sessioncmd.Lifecycle
	Execution  *execution.Runner
}

func OpenLocal(profileDir, version string, driver *tmux.Driver) (*Local, error) {
	if driver == nil {
		return nil, errors.New("local application requires an explicit tmux driver")
	}
	if err := driver.SyncEnvironment(); err != nil {
		return nil, err
	}
	cfg, err := config.Default()
	if err != nil {
		return nil, err
	}
	engine, err := status.NewEngine(cfg)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		return nil, err
	}
	st, err := store.Open(filepath.Join(profileDir, "state.db"))
	if err != nil {
		return nil, err
	}
	if err := sessioncmd.ApplyBindingSettings(st, driver); err != nil {
		st.Close()
		return nil, err
	}
	optionalGitDriver, _ := git.New()
	// A notify_command from an older release is carried into hooks.toml
	// here, on the profile this process already chose. A short command
	// and the MCP server leave that to the next manager start.
	lifecyclehook.CarryNotifyCommand(profileDir, st)
	events := lifecyclehook.New(lifecyclehook.Options{
		ConfigDir: profileDir,
		Store:     st,
		Version:   version,
		Show:      notify.ShowCommand,
	})
	// The TUI and serve both start here, so one of them reports a new
	// version when several start together.
	lifecyclehook.LogAnnounceError(profileDir, lifecyclehook.EventUpgraded, lifecyclehook.AnnounceUpgrade(st, events, version))
	runtime := sessioncmd.Runtime{
		Config: cfg, Store: st, Driver: driver, Hooks: hooks.NewManager(profileDir),
		Git: optionalGitDriver, Snapshot: st.SetSnapshot, Events: events,
	}
	backend, err := sessioncmd.BorrowBackend(runtime)
	if err != nil {
		st.Close()
		return nil, err
	}
	lifecycle, err := backend.Lifecycle()
	if err != nil {
		st.Close()
		return nil, err
	}
	runner := execution.New(execution.Dependencies{
		Store: st, TMux: driver, Engine: engine, Hooks: runtime.Hooks, Git: optionalGitDriver,
		Inbox: sessioncmd.NewInboxOwner(st), Notify: notify.Notify, Events: events,
		TakeFocus: func() (string, bool) { return notify.TakeFocus(profileDir) },
	}, execution.OptionsFromConfig(cfg))
	return &Local{ProfileDir: profileDir, Runtime: runtime, Engine: engine, Backend: backend, Lifecycle: lifecycle, Execution: runner}, nil
}

// A drain that outlasts drainNoticeAfter says so, since the screen is
// already gone and the process would otherwise look hung.
var (
	drainNoticeAfter           = time.Second
	drainNoticeOut   io.Writer = os.Stderr
)

func (l *Local) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), lifecyclehook.DrainQuit)
	defer cancel()
	notice := time.AfterFunc(drainNoticeAfter, func() {
		fmt.Fprintf(drainNoticeOut, "Waiting up to %s for running hooks to finish.\n", lifecyclehook.DrainQuit)
	})
	l.closeHooks(ctx)
	notice.Stop()
	return l.Runtime.Store.Close()
}

// StopHooks cancels running hooks and drops queued ones without closing the
// store, for a quit that abandoned effects still holding it.
func (l *Local) StopHooks() {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	l.closeHooks(ctx)
}

func (l *Local) closeHooks(ctx context.Context) {
	if dispatcher, ok := l.Runtime.Events.(*lifecyclehook.Dispatcher); ok {
		dispatcher.Close(ctx)
	}
}
