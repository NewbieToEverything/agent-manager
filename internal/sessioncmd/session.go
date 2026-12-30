package sessioncmd

import (
	"cmp"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/YoanWai/agent-manager/clis"
	"github.com/YoanWai/agent-manager/internal/catalog"
	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/git"
	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/store"
	"github.com/YoanWai/agent-manager/internal/tmux"
	"github.com/charmbracelet/x/ansi"
)

type Session struct {
	ID             string `json:"id" jsonschema:"agent session id"`
	Name           string `json:"name" jsonschema:"session name shown in Agent Manager"`
	Tool           string `json:"tool" jsonschema:"agent CLI the session runs"`
	Group          string `json:"group" jsonschema:"group path holding the session; empty is the root"`
	Directory      string `json:"directory" jsonschema:"session's current working directory, or its launch directory when stopped"`
	Status         string `json:"status" jsonschema:"Agent Manager status: starting, working, waiting, finished, idle, errored or dead"`
	Running        bool   `json:"running" jsonschema:"whether the session currently has a live tmux pane"`
	Archived       bool   `json:"archived" jsonschema:"whether the session is archived out of the active list"`
	Branch         string `json:"branch,omitempty" jsonschema:"branch of the worktree Agent Manager created for this session, when it has one"`
	Environment    string `json:"environment,omitempty" jsonschema:"environment profile the session launches under, when it has one"`
	AgentSessionID string `json:"agent_session_id,omitempty" jsonschema:"the agent CLI's own id for the conversation this session holds, once known"`
	SpawnedBy      string `json:"spawned_by,omitempty" jsonschema:"id of the session that created this Manager session, when recorded"`
	Self           bool   `json:"self" jsonschema:"whether this row is the calling session itself"`
	Queued         int    `json:"queued,omitempty" jsonschema:"messages from other agents waiting to be typed in once this session is at rest; set in session lists"`
	Warning        string `json:"warning,omitempty" jsonschema:"set when the session started without the agent-manager tools because registering them timed out; it registers again on the next launch"`
}

type SessionScreen struct {
	Session Session `json:"session"`
	Output  string  `json:"output" jsonschema:"plain text currently visible in the session pane, less the hint a CLI draws into its empty prompt"`
}

// screenOutput is a captured pane without its trailing line breaks, and
// without its escape sequences unless styled.
func screenOutput(pane string, styled bool) string {
	if !styled {
		pane = ansi.Strip(pane)
	}
	return strings.TrimRight(pane, "\r\n")
}

type Sessions struct {
	commands
	newGit       func() (*git.Driver, error)
	archiveOwner ArchiveOwner
	// loadCatalog is swapped in tests.
	loadCatalog func(configDir, toolName string, tool config.CLI, env store.EnvProfile) (catalog.Catalog, error)
}

func NewSessions(configDir string, words Vocabulary) *Sessions {
	return newSessions(configDir, words, tmux.New, git.New)
}

func NewSessionsWithBackend(backend *Backend, words Vocabulary) *Sessions {
	if backend == nil {
		panic("session command backend is required")
	}
	return &Sessions{
		commands:    commands{configDir: backend.configDir, words: words, backend: backend},
		newGit:      backend.gitDriver,
		loadCatalog: loadCatalog,
	}
}

func newSessions(configDir string, words Vocabulary, newDriver func() (*tmux.Driver, error), newGit func() (*git.Driver, error)) *Sessions {
	return &Sessions{
		commands:    commands{configDir: configDir, words: words, newDriver: newDriver, loadConfig: clis.Default},
		newGit:      newGit,
		loadCatalog: loadCatalog,
	}
}

// agent resolves a target id to an agent session, refusing the ids that
// belong to terminals so an agent never types a sentence at a shell.
func (r *runtime) agent(id string) (store.Session, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return store.Session{}, fmt.Errorf("session_id is empty; call %s to get one", r.words.ListSessions)
	}
	sess, err := r.store.Get(id)
	if errors.Is(err, sql.ErrNoRows) {
		return store.Session{}, fmt.Errorf("session %s does not exist; call %s for current ids", id, r.words.ListSessions)
	}
	if err != nil {
		return store.Session{}, err
	}
	if r.cfg.IsTool(sess.Tool) {
		return store.Session{}, fmt.Errorf("session %s is a terminal, not an agent; use the terminal tools for it", id)
	}
	return sess, nil
}

func (r *runtime) sessionInfo(sess store.Session, running, self bool) Session {
	return sessionRow(sess, running, self, r.currentPath(sess, running))
}

func (r *runtime) currentPath(sess store.Session, running bool) string {
	if !running {
		return ""
	}
	path, _ := r.driver.PaneCurrentPath(sess.ID)
	return path
}

func sessionRow(sess store.Session, running, self bool, path string) Session {
	return Session{
		ID:             sess.ID,
		Name:           sess.Name,
		Tool:           sess.Tool,
		Group:          sess.Group,
		Directory:      cmp.Or(path, sess.Cwd),
		Status:         sess.Status,
		Running:        running,
		Archived:       sess.Archived,
		Branch:         sess.WorktreeBranch,
		Environment:    sess.Environment,
		AgentSessionID: sess.AgentSessionID,
		SpawnedBy:      sess.SpawnedBy,
		Self:           self,
	}
}

// List leaves archived rows out unless includeArchived is set: they outnumber
// the live ones by orders of magnitude and callers poll this list. A caller
// finds itself by its own row, so that one always stays.
func (s *Sessions) List(sessionID string, includeArchived bool) ([]Session, error) {
	runtime, err := s.open()
	if err != nil {
		return nil, err
	}
	defer runtime.Close()
	caller, err := runtime.optionalCaller(sessionID)
	if err != nil {
		return nil, err
	}
	stored, err := runtime.store.ListSessions(includeArchived)
	if err != nil {
		return nil, err
	}
	if caller.Archived && !slices.ContainsFunc(stored, func(sess store.Session) bool { return sess.ID == caller.ID }) {
		stored = append(stored, caller)
	}
	panes, err := runtime.driver.Panes()
	if err != nil {
		return nil, err
	}
	queued, err := runtime.store.QueuedCounts()
	if err != nil {
		return nil, err
	}
	sessions := make([]Session, 0)
	for _, sess := range stored {
		if runtime.cfg.IsTool(sess.Tool) {
			continue
		}
		pane, running := panes[sess.ID]
		row := sessionRow(sess, running, sess.ID == sessionID, pane.Path)
		row.Queued = queued[sess.ID]
		sessions = append(sessions, row)
	}
	return sessions, nil
}

func (s *Sessions) Read(sessionID, targetID string) (SessionScreen, error) {
	return s.read(sessionID, targetID, false)
}

// ReadStyled is Read with the screen's escape sequences kept, for a manager
// painting it over SSH in its colors.
func (s *Sessions) ReadStyled(sessionID, targetID string) (SessionScreen, error) {
	return s.read(sessionID, targetID, true)
}

func (s *Sessions) read(sessionID, targetID string, styled bool) (SessionScreen, error) {
	runtime, err := s.open()
	if err != nil {
		return SessionScreen{}, err
	}
	defer runtime.Close()
	if _, err := runtime.optionalCaller(sessionID); err != nil {
		return SessionScreen{}, err
	}
	target, err := runtime.agent(targetID)
	if err != nil {
		return SessionScreen{}, err
	}
	running := runtime.driver.Exists(target.ID)
	var pane string
	var caretY int
	if running {
		pane, _, caretY, err = runtime.driver.CaretFrame(target.ID)
	} else {
		pane, err = runtime.store.Snapshot(target.ID)
		// A snapshot keeps no caret, so its composer is looked for from
		// below its last row.
		caretY = strings.Count(pane, "\n") + 1
	}
	if err != nil {
		return SessionScreen{}, err
	}
	if !running && pane == "" {
		return SessionScreen{}, fmt.Errorf("session %s is not running and has no captured screen", target.ID)
	}
	if !styled {
		engine, err := status.NewEngine(runtime.cfg)
		if err != nil {
			return SessionScreen{}, err
		}
		pane = status.WithoutComposerHint(engine, target.Tool, pane, caretY)
	}
	return SessionScreen{
		Session: runtime.sessionInfo(target, running, target.ID == sessionID),
		Output:  screenOutput(pane, styled),
	}, nil
}
