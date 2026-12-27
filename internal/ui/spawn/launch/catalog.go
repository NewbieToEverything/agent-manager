package launch

import (
	"context"
	"errors"
	"time"

	"github.com/YoanWai/agent-manager/internal/catalog"
	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/store"
	tea "github.com/charmbracelet/bubbletea"
)

// CatalogKey is a CLI and the environment profile it is asked under, "" for
// the manager's own environment.
type CatalogKey struct{ Tool, Env string }

// CatalogState is one CLI's answer: what it listed, why it failed, and when
// it was asked, so a running manager rereads a kept answer without asking on
// every frame.
type CatalogState struct {
	Cat       catalog.Catalog
	Err       error
	Loaded    bool
	Loading   bool
	CheckedAt time.Time
	// vars stamps the profile's variables the answer is for. From each look
	// until its read of the profile is in, checking withholds the answer.
	vars     string
	look     int
	checking bool
}

// A running manager rereads the kept answer to catch a CLI upgrade or a
// spawn's refresh, and retries a failure sooner, since a login may be all it
// lacked.
const (
	CatalogRecheck = 10 * time.Minute
	CatalogRetry   = 30 * time.Second
)

// ProfileMsg carries the read of an environment profile a look at a CLI's
// answer starts with.
type ProfileMsg struct {
	Tool string
	Env  store.EnvProfile
	Err  error
	look int
}

// CatalogMsg carries a CLI's answer under Env. Stale is shown while a fresh
// answer is asked.
type CatalogMsg struct {
	Tool  string
	Env   store.EnvProfile
	Cat   catalog.Catalog
	Err   error
	Stale bool
}

// EnsureCatalog reads the kept answer or asks the CLI off the update path,
// since an answer takes up to seconds. An environment's variables are read
// first, since a shell can have edited them since the last look.
func (s *State) EnsureCatalog(cfg config.Config, configDir string, st *store.Store, key CatalogKey, now time.Time) tea.Cmd {
	if cfg.CLIs[key.Tool].Models == nil {
		return nil
	}
	if s.Catalogs == nil {
		s.Catalogs = map[CatalogKey]*CatalogState{}
	}
	state := s.Catalogs[key]
	if state == nil {
		state = &CatalogState{}
		s.Catalogs[key] = state
	}
	if key.Env == "" {
		return state.ask(cfg, configDir, key.Tool, store.EnvProfile{}, now)
	}
	state.look++
	state.checking = true
	look := state.look
	return func() tea.Msg {
		vars, err := st.LaunchEnv(key.Env)
		return ProfileMsg{Tool: key.Tool, Env: store.EnvProfile{Name: key.Env, Vars: vars}, Err: err, look: look}
	}
}

// ApplyProfile drops the answer an edited or removed profile no longer
// stands for, and returns the command that asks when a read is due.
func (s *State) ApplyProfile(msg ProfileMsg, cfg config.Config, configDir string, now time.Time) tea.Cmd {
	state := s.Catalogs[CatalogKey{msg.Tool, msg.Env.Name}]
	if msg.look != state.look {
		return nil
	}
	state.checking = false
	if msg.Err != nil {
		*state = CatalogState{Err: msg.Err, Loaded: true, look: state.look}
		return nil
	}
	if vars := catalog.VarsStamp(msg.Env); vars != state.vars {
		*state = CatalogState{vars: vars, look: state.look}
	}
	return state.ask(cfg, configDir, msg.Tool, msg.Env, now)
}

func (state *CatalogState) ask(cfg config.Config, configDir, toolName string, env store.EnvProfile, now time.Time) tea.Cmd {
	tool := cfg.CLIs[toolName]
	if state.Loading {
		return nil
	}
	// An old CLI changes when the user updates it, so the next open asks again.
	var outdated config.OutdatedToolError
	if !errors.As(state.Err, &outdated) {
		recheck := CatalogRecheck
		if state.Err != nil {
			recheck = CatalogRetry
		}
		if state.Loaded && now.Sub(state.CheckedAt) < recheck {
			return nil
		}
	}
	state.Loading = true
	return func() tea.Msg {
		if err := config.CheckVersion(tool); err != nil {
			return CatalogMsg{Tool: toolName, Env: env, Err: err}
		}
		if cat, fresh, ok := catalog.Cached(configDir, toolName, tool, env); ok {
			return CatalogMsg{Tool: toolName, Env: env, Cat: cat, Stale: !fresh}
		}
		return refreshCatalog(configDir, toolName, tool, env)
	}
}

func refreshCatalog(configDir, toolName string, tool config.CLI, env store.EnvProfile) tea.Msg {
	cat, err := catalog.Refresh(context.Background(), configDir, toolName, tool, env)
	return CatalogMsg{Tool: toolName, Env: env, Cat: cat, Err: err}
}

// Apply keeps a CLI's answer, and asks again when the kept one was stale,
// returning the command that asks. Outdated reports the CLI version error
// the answer held, so the root can open its update dialog. An answer for a
// profile's earlier variables is dropped: the edited profile is asked already.
func (s *State) Apply(msg CatalogMsg, cfg config.Config, configDir string, now time.Time) (outdated *config.OutdatedToolError, cmd tea.Cmd) {
	key := CatalogKey{msg.Tool, msg.Env.Name}
	state := s.Catalogs[key]
	if state == nil {
		state = &CatalogState{}
		s.Catalogs[key] = state
	}
	if state.vars != catalog.VarsStamp(msg.Env) {
		return nil, nil
	}
	if msg.Err == nil {
		state.Cat = msg.Cat
	}
	state.Err = msg.Err
	state.Loaded = true
	state.Loading = msg.Stale
	state.CheckedAt = now
	var found config.OutdatedToolError
	if errors.As(msg.Err, &found) {
		outdated = &found
	}
	if !msg.Stale {
		return outdated, nil
	}
	tool := cfg.CLIs[msg.Tool]
	return outdated, func() tea.Msg { return refreshCatalog(configDir, msg.Tool, tool, msg.Env) }
}

// Answer hands a caller a copy of one CLI's answer, so only Apply changes
// what the CLI said.
func (s *State) Answer(key CatalogKey) *Answer {
	state := s.Catalogs[key]
	if state == nil {
		return nil
	}
	if state.checking {
		return &Answer{Loading: true}
	}
	return &Answer{Cat: state.Cat, Err: state.Err, Loaded: state.Loaded, Loading: state.Loading}
}

type Answer struct {
	Cat     catalog.Catalog
	Err     error
	Loaded  bool
	Loading bool
}
