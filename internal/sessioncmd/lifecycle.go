package sessioncmd

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/launch"
	"github.com/YoanWai/agent-manager/internal/lifecyclehook"
	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/store"
	"github.com/google/uuid"
)

type PaneSize struct {
	Width  int
	Height int
}

type LaunchRequest struct {
	Session          store.Session
	Tool             config.CLI
	BaseCommand      string
	Pane             PaneSize
	BesideSessionID  string
	RollbackWorktree bool
	// Reason is session_start's reason. A shell launch (a terminal, the
	// installer tab) leaves it empty, since a shell row emits nothing.
	Reason string
}

type LaunchResult struct {
	Session    store.Session
	LabelError error
	// Warning is set when the agent started without the agent-manager tools
	// because registering them timed out.
	Warning string
}

// Caveat is what the UI reports after a launch that went through: a label
// that could not be set, or an agent that started without the
// agent-manager tools. It is nil when there is nothing to report.
func (r LaunchResult) Caveat() error {
	return caveat(r.LabelError, r.Warning)
}

// Caveat is what the UI reports after a relaunch that went through; see
// LaunchResult.Caveat.
func (r RelaunchResult) Caveat() error {
	return caveat(r.LabelError, r.Warning)
}

func caveat(labelErr error, warning string) error {
	if warning == "" {
		return labelErr
	}
	if labelErr == nil {
		return errors.New(warning)
	}
	return fmt.Errorf("%w; %s", labelErr, warning)
}

type RelaunchResult struct {
	Session      store.Session
	LaunchedAt   time.Time
	ReusedPane   bool
	Degraded     bool
	LabelError   error
	Conversation string
	// Warning is set when the agent started without the agent-manager tools
	// because registering them timed out.
	Warning string
}

type ArchiveSelection struct {
	RootID    string
	Sessions  []store.Session
	GroupPath string
	// Reason is session_archive or session_restore's reason. Empty is
	// emitted as given. A live archive's session_kill uses archive, or
	// after_turn when Reason is after_turn.
	Reason string
}

type ArchiveResult struct {
	GroupChanged bool
	Sessions     []store.Session
	GroupPath    string
	Archived     bool
	LabelError   error
}

type DeleteSelection struct {
	Sessions     []store.Session
	GroupPath    string
	ArchivedOnly bool
}

type DeleteResult struct {
	Deleted       []store.Session
	RemovedGroups []string
	Notice        string
}

// Lifecycle owns the ordered store, tmux, hook, and worktree effects shared
// by the interactive manager and session-scoped commands. Its runtime is
// borrowed; closing resources remains the composing process's responsibility.
type Lifecycle struct {
	runtime  Runtime
	setLabel func(string, string) error
	killPane func(string) error
}

func NewLifecycle(runtime Runtime) (*Lifecycle, error) {
	if err := validateRuntime(runtime); err != nil {
		return nil, err
	}
	return &Lifecycle{runtime: runtime, setLabel: runtime.Driver.SetLabel, killPane: runtime.Driver.Kill}, nil
}

func (l *Lifecycle) requireHooks() error {
	if l.runtime.Hooks == nil {
		return errors.New("lifecycle operation requires a hook manager")
	}
	return nil
}

func (l *Lifecycle) paneSize(requested PaneSize) (PaneSize, error) {
	if requested.Width > 0 && requested.Height > 0 {
		return requested, nil
	}
	width, height, err := l.runtime.Store.PaneSize()
	return PaneSize{Width: width, Height: height}, err
}

// createPane installs the server-wide bindings from the stored settings,
// which another process may have changed since this one read them.
func (l *Lifecycle) createPane(sess store.Session, command string, env map[string]string, size PaneSize) error {
	if err := ApplyBindingSettings(l.runtime.Store, l.runtime.Driver); err != nil {
		return err
	}
	return l.runtime.Driver.Create(sess.ID, sess.Cwd, command, env, size.Width, size.Height)
}

func (l *Lifecycle) discardWorktree(sess store.Session) {
	if sess.WorktreeRepo == "" || l.runtime.Git == nil {
		return
	}
	base, err := groupBase(l.runtime.Store, sess.Group)
	if err != nil {
		return
	}
	_, _ = l.runtime.Git.RemoveWorktreeIfClean(sess.WorktreeRepo, sess.Cwd, sess.WorktreeBranch, base)
}

// WorktreeRequest asks Spawn for the session's own checkout of the
// repository its Cwd is in.
type WorktreeRequest struct {
	Base  string
	Fetch bool
}

type SpawnRequest struct {
	Session  store.Session
	Tool     config.CLI
	Plan     launch.Plan
	Pane     PaneSize
	Worktree *WorktreeRequest
}

// Spawn is the one path a new session takes, from the manager and from the
// CLI: it opens the worktree the request asks for, fills the row from the
// launch plan, and launches it, handing the worktree back if that fails.
func (l *Lifecycle) Spawn(request SpawnRequest) (LaunchResult, error) {
	if err := l.ValidatePlacement(request.Session); err != nil {
		return LaunchResult{}, err
	}
	sess := request.Session
	if request.Worktree != nil {
		if l.runtime.Git == nil {
			return LaunchResult{}, errors.New("worktree sessions need git installed")
		}
		root, err := l.runtime.Git.RepoRoot(sess.Cwd)
		if err != nil {
			return LaunchResult{}, err
		}
		if request.Worktree.Fetch {
			// Offline or refused, the worktree branches from the last fetch instead.
			_ = l.runtime.Git.FetchBase(root, request.Worktree.Base)
		}
		path, branch, err := l.runtime.Git.AddWorktree(root, sess.Name, request.Worktree.Base)
		if err != nil {
			return LaunchResult{}, err
		}
		sess.Cwd, sess.WorktreeRepo, sess.WorktreeBranch = path, root, branch
	}
	// Starting until the agent first draws to its pane, so the row shows a
	// launch state immediately; the poller flips it.
	sess.Status = status.Starting
	sess.AgentSessionID = request.Plan.AgentSessionID
	sess.PendingInputs = request.Plan.PendingInputs
	sess.LaunchPrompt = request.Plan.LaunchPrompt
	return l.Launch(LaunchRequest{
		Session:          sess,
		Tool:             request.Tool,
		BaseCommand:      request.Plan.Command,
		Pane:             request.Pane,
		RollbackWorktree: sess.WorktreeRepo != "",
		Reason:           lifecyclehook.ReasonSpawn,
	})
}

// Launch creates the pane before its row and rolls the pane back if the row
// cannot be persisted. A label failure is returned separately because the UI
// reports it while agent commands historically treat it as cosmetic.
func (l *Lifecycle) Launch(request LaunchRequest) (LaunchResult, error) {
	if err := l.ValidatePlacement(request.Session); err != nil {
		if request.RollbackWorktree {
			l.discardWorktree(request.Session)
		}
		return LaunchResult{}, err
	}
	if err := l.requireHooks(); err != nil {
		return LaunchResult{}, err
	}
	sess := request.Session
	if sess.CreatedAt.IsZero() {
		sess.CreatedAt = time.Now()
	}
	if sess.LastStatusAt.IsZero() {
		sess.LastStatusAt = sess.CreatedAt
	}
	discard := func() {
		if request.RollbackWorktree {
			l.discardWorktree(sess)
		}
	}
	profile, err := l.runtime.Store.LaunchEnv(sess.Environment)
	if err != nil {
		discard()
		return LaunchResult{}, err
	}
	command, env, warning, err := launch.Environment(l.runtime.Hooks, sess.Tool, request.Tool, request.BaseCommand, sess.ID, sess.Cwd, time.Time{}, profile)
	if err != nil {
		discard()
		return LaunchResult{}, err
	}
	size, err := l.paneSize(request.Pane)
	if err != nil {
		discard()
		return LaunchResult{}, err
	}
	if err := l.createPane(sess, command, env, size); err != nil {
		discard()
		return LaunchResult{}, err
	}
	sess.TmuxSocket = l.runtime.Driver.SocketPath()
	create := l.runtime.Store.CreateActiveSession
	if request.BesideSessionID != "" {
		create = func(row store.Session) error {
			return l.runtime.Store.CreateActiveSessionBeside(row, request.BesideSessionID)
		}
	}
	if err := create(sess); err != nil {
		killErr := l.killPane(sess.ID)
		_ = l.runtime.Hooks.Remove(sess.ID)
		discard()
		if killErr != nil {
			return LaunchResult{}, errors.Join(err, fmt.Errorf("pane %s is still running and has no row: %w", sess.ID, killErr))
		}
		return LaunchResult{}, err
	}
	if request.BesideSessionID != "" {
		stored, err := l.runtime.Store.Get(sess.ID)
		if err != nil {
			l.emitStart(sess, request.Reason)
			return LaunchResult{}, err
		}
		sess = stored
	}
	l.emitStart(sess, request.Reason)
	return LaunchResult{
		Session:    sess,
		LabelError: l.setLabel(sess.ID, SessionLabel(sess.Group, sess.Name)),
		Warning:    warning,
	}, nil
}

// Kill leaves the row and conversation intact for revive. Pane capture is
// best effort, but a captured frame must be persisted before the pane dies.
func (l *Lifecycle) Kill(sess store.Session) (store.Session, error) {
	return l.kill(sess, lifecyclehook.ReasonKill)
}

func (l *Lifecycle) kill(sess store.Session, reason string) (store.Session, error) {
	return l.stop(sess, reason, true)
}

// Revive relaunches a dead session or an agent that quit to its shell. The
// row is read again first, since the listed copy can predate the last
// conversation the agent reported, and the agent's last conversation is
// settled before the revive command is built.
func (l *Lifecycle) Revive(listed store.Session, pane PaneSize) (RelaunchResult, error) {
	if err := l.requireHooks(); err != nil {
		return RelaunchResult{}, err
	}
	sess, err := l.runtime.Store.RequireSession(listed.ID)
	if err != nil {
		return RelaunchResult{}, err
	}
	if sess.Archived {
		return RelaunchResult{}, fmt.Errorf("session %s is archived; restore it before reviving", sess.Name)
	}
	return l.revive(sess, pane, lifecyclehook.ReasonRevive, resumeOverride{})
}

// ReviveConversation revives like Revive, resuming conversation resume
// instead of the one the row holds, and records it on the row once the
// launch is up.
func (l *Lifecycle) ReviveConversation(listed store.Session, pane PaneSize, resume string) (RelaunchResult, error) {
	if strings.TrimSpace(resume) == "" {
		return l.Revive(listed, pane)
	}
	if err := l.requireHooks(); err != nil {
		return RelaunchResult{}, err
	}
	sess, err := l.runtime.Store.RequireSession(listed.ID)
	if err != nil {
		return RelaunchResult{}, err
	}
	if sess.Archived {
		return RelaunchResult{}, fmt.Errorf("session %s is archived; restore it before reviving", sess.Name)
	}
	tool, ok := l.runtime.Config.Pane(sess.Tool)
	if !ok {
		return RelaunchResult{}, fmt.Errorf("%s is no longer configured", sess.Tool)
	}
	if _, err := resolveTerminalDirectory(sess.Cwd); err != nil {
		return RelaunchResult{}, fmt.Errorf("working directory no longer exists: %s", sess.Cwd)
	}
	if err := refuseRunningPane(l.runtime.Driver, sess); err != nil {
		return RelaunchResult{}, err
	}
	override, err := checkReviveResume(l.runtime.Store, sess, tool, resume)
	if err != nil {
		return RelaunchResult{}, err
	}
	return l.revive(sess, pane, lifecyclehook.ReasonRevive, override)
}

func (l *Lifecycle) revive(sess store.Session, pane PaneSize, reason string, override resumeOverride) (RelaunchResult, error) {
	var err error
	tool, ok := l.runtime.Config.Pane(sess.Tool)
	if !ok {
		return RelaunchResult{}, fmt.Errorf("%s is no longer configured", sess.Tool)
	}
	if _, err := resolveTerminalDirectory(sess.Cwd); err != nil {
		return RelaunchResult{}, fmt.Errorf("working directory no longer exists: %s", sess.Cwd)
	}
	if l.runtime.Config.IsTool(sess.Tool) && l.runtime.Driver.Exists(sess.ID) {
		return RelaunchResult{}, fmt.Errorf("%s is a shell; its pane is already open", sess.Name)
	}
	degraded := func(sess store.Session) bool {
		return sess.AgentSessionID == "" && tool.ResumeByIDCommand != "" && tool.ResumePickerCommand == ""
	}
	if l.runtime.Driver.Exists(sess.ID) {
		relaunched, warning, err := RelaunchInPane(l.runtime.Driver, l.runtime.Store, l.runtime.Hooks, l.runtime.Events, sess.ID, tool, reason, override)
		if err != nil {
			return RelaunchResult{}, err
		}
		if override.id == "" && relaunched.AgentSessionID == "" && tool.ResumePickerKeys != "" {
			InjectPickerKeys(l.runtime.Driver, relaunched.ID, tool)
		}
		relaunched.Status = status.Starting
		return RelaunchResult{Session: relaunched, LaunchedAt: relaunched.AgentLaunchedAt, ReusedPane: true, Degraded: degraded(relaunched), Warning: warning}, nil
	}
	if sess, err = settleBeforeRevive(l.runtime.Store, l.runtime.Hooks, sess, tool, true); err != nil {
		return RelaunchResult{}, err
	}
	tool = tool.WithChoice(sess.Choice)
	conversation := override.conversation(sess.AgentSessionID)
	if err := SnapshotRelaunch(l.runtime.Store, sess, tool, conversation); err != nil {
		return RelaunchResult{}, err
	}
	chosen := sess
	chosen.AgentSessionID = conversation
	result, err := l.launchExisting(sess, tool, launch.ReviveCommand(tool, conversation), pane, degraded(chosen), override.id == "", reason, conversation, func(at time.Time) error {
		return l.runtime.Store.SetAgentLaunchedAt(sess.ID, at)
	})
	if err != nil {
		return result, err
	}
	if result.Session, err = override.adopt(l.runtime.Store, result.Session, result.LaunchedAt); err != nil {
		_, cleanupErr := l.stopFailedLaunch(result.Session, true)
		return RelaunchResult{}, errors.Join(err, cleanupErr)
	}
	return result, nil
}

func (l *Lifecycle) Restart(listed store.Session, pane PaneSize) (RelaunchResult, error) {
	if err := l.requireHooks(); err != nil {
		return RelaunchResult{}, err
	}
	sess, err := l.runtime.Store.RequireSession(listed.ID)
	if err != nil {
		return RelaunchResult{}, err
	}
	if sess.Archived {
		return RelaunchResult{}, fmt.Errorf("session %s is archived; restore it before restarting", sess.Name)
	}
	tool, ok := l.runtime.Config.Pane(sess.Tool)
	if !ok {
		return RelaunchResult{}, fmt.Errorf("%s is no longer configured", sess.Tool)
	}
	if _, err := resolveTerminalDirectory(sess.Cwd); err != nil {
		return RelaunchResult{}, fmt.Errorf("working directory no longer exists: %s", sess.Cwd)
	}
	// The launch checks this too, but only once the running pane is gone.
	if err := config.CheckVersion(tool); err != nil {
		return RelaunchResult{}, err
	}
	if l.runtime.Driver.Exists(sess.ID) {
		if _, err := l.kill(sess, lifecyclehook.ReasonRestart); err != nil {
			return RelaunchResult{}, err
		}
	}
	tool = tool.WithChoice(sess.Choice)
	baseCommand, agentSessionID := tool.Command, ""
	if tool.SessionIDFlag != "" {
		agentSessionID = uuid.NewString()
		baseCommand += " " + tool.SessionIDFlag + " " + agentSessionID
	}
	if err := SnapshotRelaunch(l.runtime.Store, sess, tool, agentSessionID); err != nil {
		return RelaunchResult{}, err
	}
	result, err := l.launchExisting(sess, tool, baseCommand, pane, false, false, lifecyclehook.ReasonRestart, agentSessionID, func(at time.Time) error {
		return l.runtime.Store.RestartAgent(sess.ID, agentSessionID, at)
	})
	if err == nil {
		if result.Session.AgentSessionID != "" {
			result.Session.RetiredAgentSessionID = result.Session.AgentSessionID
		}
		result.Session.AgentSessionID = agentSessionID
	}
	result.Conversation = agentSessionID
	return result, err
}

func (l *Lifecycle) launchExisting(sess store.Session, tool config.CLI, baseCommand string, pane PaneSize, degraded, injectPicker bool, reason, conversation string, bind func(time.Time) error) (result RelaunchResult, launchErr error) {
	launchedAt := time.Now()
	profile, err := l.runtime.Store.LaunchEnv(sess.Environment)
	if err != nil {
		return RelaunchResult{}, err
	}
	command, env, warning, err := launch.Environment(l.runtime.Hooks, sess.Tool, tool, baseCommand, sess.ID, sess.Cwd, launchedAt, profile)
	if err != nil {
		return RelaunchResult{}, err
	}
	size, err := l.paneSize(pane)
	if err != nil {
		return RelaunchResult{}, err
	}
	if err := l.createPane(sess, command, env, size); err != nil {
		return RelaunchResult{}, err
	}
	var announced bool
	stopped := sess
	defer func() {
		if launchErr != nil {
			_, cleanupErr := l.stopFailedLaunch(stopped, announced)
			if cleanupErr != nil {
				launchErr = errors.Join(launchErr, fmt.Errorf("stop failed launch of %s: %w", sess.Name, cleanupErr))
			}
		}
	}()
	if err := bind(launchedAt); err != nil {
		return RelaunchResult{}, err
	}
	if err := l.runtime.Store.SetTmuxSocket(sess.ID, l.runtime.Driver.SocketPath()); err != nil {
		return RelaunchResult{}, err
	}
	labelErr := l.setLabel(sess.ID, SessionLabel(sess.Group, sess.Name))
	if err := l.runtime.Store.UpdateStatus(sess.ID, status.Starting); err != nil {
		return RelaunchResult{}, err
	}
	sess.Status = status.Starting
	sess.AgentLaunchedAt = launchedAt
	started := sess
	started.AgentSessionID = conversation
	l.emitStart(started, reason)
	announced, stopped = true, started
	if err := l.runtime.Store.SetAcked(sess.ID, false); err != nil {
		return RelaunchResult{}, err
	}
	sess.Acked, sess.Flagged = false, false
	if injectPicker && sess.AgentSessionID == "" && tool.ResumePickerKeys != "" {
		InjectPickerKeys(l.runtime.Driver, sess.ID, tool)
	}
	return RelaunchResult{Session: sess, LaunchedAt: launchedAt, Degraded: degraded, LabelError: labelErr, Warning: warning}, nil
}

// SetArchivedForSession archives without stopping panes. Restoration remains single-session.
func (l *Lifecycle) SetArchivedForSession(callerID, targetID string, archived bool, words Vocabulary) (Session, error) {
	return l.archiveSession(ArchiveRequest{CallerID: callerID, TargetID: targetID, Archived: archived, Words: words})
}

// ArchiveForHuman preserves the interactive action: capture every live pane
// before ending any of them, then archive the selected rows or group.
func (l *Lifecycle) ArchiveForHuman(selection ArchiveSelection) (ArchiveResult, error) {
	partial := func(sessions []store.Session, archived bool) ArchiveResult {
		return ArchiveResult{Sessions: sessions, GroupPath: selection.GroupPath, Archived: archived, GroupChanged: archived && selection.GroupPath != ""}
	}
	check := func() error {
		if selection.RootID == "" && selection.GroupPath == "" {
			return nil
		}
		rows, err := l.runtime.Store.ListSessions(true)
		if err != nil {
			return err
		}
		current, err := store.CheckSessionSelection(rows, selection.RootID, selection.GroupPath, selection.Sessions, false)
		if err == nil && selection.Reason == lifecyclehook.ReasonAfterTurn {
			root, expected := current[0], selection.Sessions[0]
			if root.AfterTurn != expected.AfterTurn || !root.AfterTurnAt.Equal(expected.AfterTurnAt) || !slices.Contains(status.Resting, root.Status) {
				return fmt.Errorf("archive request changed after the turn ended")
			}
		}
		return err
	}
	if err := check(); err != nil {
		return partial(nil, false), err
	}
	var toStop []store.Session
	preserved := map[string]bool{}
	for _, sess := range selection.Sessions {
		if selection.RootID != "" && sess.ID != selection.RootID && sess.Archived {
			preserved[sess.ID] = true
			continue
		}
		if !l.runtime.Driver.Exists(sess.ID) {
			continue
		}
		pane, err := l.runtime.Driver.CapturePane(sess.ID)
		if err != nil {
			return partial(nil, false), err
		}
		if pane != "" {
			if err := l.runtime.Snapshot(sess.ID, pane); err != nil {
				return partial(nil, false), err
			}
		}
		toStop = append(toStop, sess)
	}
	killReason := lifecyclehook.ReasonArchive
	if selection.Reason == lifecyclehook.ReasonAfterTurn {
		killReason = lifecyclehook.ReasonAfterTurn
	}
	var stopped []store.Session
	for _, sess := range toStop {
		if err := check(); err != nil {
			return partial(stopped, false), err
		}
		killed, err := l.stop(sess, killReason, false)
		if err != nil {
			return partial(stopped, false), err
		}
		stopped = append(stopped, killed)
	}
	if selection.RootID == "" && selection.GroupPath == "" {
		// Explicit batches keep their historical per-row archive commits.
		stoppedByID := make(map[string]store.Session, len(stopped))
		for _, row := range stopped {
			stoppedByID[row.ID] = row
		}
		rows := append([]store.Session(nil), selection.Sessions...)
		for i, row := range rows {
			if current, ok := stoppedByID[row.ID]; ok {
				row = current
				rows[i] = current
			}
			if err := l.runtime.Store.SetArchived(row.ID, true); err != nil {
				return partial(rows, false), err
			}
			rows[i].Archived = true
			l.emitArchived(rows[i], selection.Reason, true)
		}
		return partial(rows, true), nil
	}
	archived, changed, err := l.runtime.Store.ArchivePreparedSelection(selection.RootID, selection.GroupPath, selection.Sessions)
	if err != nil {
		return partial(stopped, false), err
	}
	l.emitArchiveSelection(changed, true, selection.Reason)
	return partial(slices.DeleteFunc(archived, func(row store.Session) bool { return preserved[row.ID] }), true), nil
}

func (l *Lifecycle) RestoreForHuman(selection ArchiveSelection, pane PaneSize) (result ArchiveResult, operationErr error) {
	restored := make([]store.Session, 0, len(selection.Sessions))
	started := map[string]bool{}
	groupChanged := false
	var labelErr error
	partial := func() ArchiveResult {
		return ArchiveResult{Sessions: restored, GroupPath: selection.GroupPath, LabelError: labelErr, GroupChanged: groupChanged}
	}
	// A failed archive write must not leave newly started panes running
	// outside the active inventory.
	defer func() {
		if operationErr == nil {
			return
		}
		for i, sess := range restored {
			if !started[sess.ID] || !sess.Archived {
				continue
			}
			killed, err := l.stopFailedLaunch(sess, true)
			restored[i] = killed
			if err != nil {
				operationErr = errors.Join(operationErr, fmt.Errorf("stop failed restore of %s: %w", sess.Name, err))
			}
		}
		result = partial()
	}()
	for _, sess := range selection.Sessions {
		if !l.runtime.Driver.Exists(sess.ID) {
			if err := l.requireHooks(); err != nil {
				return partial(), err
			}
			current, err := l.runtime.Store.RequireSession(sess.ID)
			if err != nil {
				return partial(), err
			}
			result, err := l.revive(current, pane, lifecyclehook.ReasonRestore, resumeOverride{})
			if err != nil {
				return partial(), err
			}
			sess = result.Session
			started[sess.ID] = true
			labelErr = errors.Join(labelErr, result.LabelError)
		}
		restored = append(restored, sess)
		if selection.GroupPath == "" {
			if err := l.runtime.Store.SetArchived(sess.ID, false); err != nil {
				return partial(), err
			}
			restored[len(restored)-1].Archived = false
			l.emitArchived(restored[len(restored)-1], lifecyclehook.ReasonUser, false)
		}
	}
	if selection.GroupPath != "" {
		before, beforeErr := l.runtime.Store.ListSessions(true)
		if err := l.runtime.Store.SetGroupArchived(selection.GroupPath, false); err != nil {
			return partial(), err
		}
		groupChanged = true
		for i := range restored {
			restored[i].Archived = false
		}
		l.emitGroupChange(selection.GroupPath, before, beforeErr, false, lifecyclehook.ReasonUser, restored)
	}
	return partial(), nil
}

// DeleteForHuman owns the destructive effects after the UI has confirmed
// them. Child terminals go first so a partial failure never leaves a row
// pointing at a parent that is already gone.
func (l *Lifecycle) DeleteForHuman(selection DeleteSelection) (DeleteResult, error) {
	if err := l.requireHooks(); err != nil {
		return DeleteResult{}, err
	}
	result := DeleteResult{Deleted: make([]store.Session, 0, len(selection.Sessions))}
	for _, sess := range deleteChildrenFirst(selection.Sessions) {
		if err := l.runtime.Driver.Kill(sess.ID); err != nil {
			return result, err
		}
		for _, remove := range []func(string) error{
			l.runtime.Hooks.Remove,
			l.runtime.Hooks.RemoveName,
			l.runtime.Hooks.RemoveReviewRepo,
			l.runtime.Hooks.RemoveReviewBase,
			l.runtime.Hooks.RemoveReviewScope,
			l.runtime.Hooks.RemoveSettings,
			l.runtime.Hooks.RemoveAgentFiles,
		} {
			if err := remove(sess.ID); err != nil {
				return result, err
			}
		}
		if err := l.runtime.Store.Delete(sess.ID); err != nil {
			return result, err
		}
		l.emitDeleted(sess)
		result.Deleted = append(result.Deleted, sess)
		l.cleanupDeletedWorktree(sess, &result)
	}
	if selection.GroupPath == "" {
		return result, nil
	}
	var err error
	if selection.ArchivedOnly {
		result.RemovedGroups, err = l.runtime.Store.PruneArchivedGroups(selection.GroupPath)
	} else {
		result.RemovedGroups, err = l.runtime.Store.DeleteGroup(selection.GroupPath)
	}
	return result, err
}

// SameSessionIDs reports whether two selections hold the same sessions, so an
// action refuses rows that changed after the user confirmed them.
func SameSessionIDs(left, right []store.Session) bool {
	if len(left) != len(right) {
		return false
	}
	ids := make(map[string]bool, len(left))
	for _, sess := range left {
		ids[sess.ID] = true
	}
	for _, sess := range right {
		if !ids[sess.ID] {
			return false
		}
		delete(ids, sess.ID)
	}
	return len(ids) == 0
}

func deleteChildrenFirst(sessions []store.Session) []store.Session {
	ordered := make([]store.Session, 0, len(sessions))
	for _, sess := range sessions {
		if sess.ParentID != "" {
			ordered = append(ordered, sess)
		}
	}
	for _, sess := range sessions {
		if sess.ParentID == "" {
			ordered = append(ordered, sess)
		}
	}
	return ordered
}

func (l *Lifecycle) cleanupDeletedWorktree(sess store.Session, result *DeleteResult) {
	if sess.WorktreeRepo == "" || l.runtime.Git == nil {
		return
	}
	sessions, err := l.runtime.Store.ListSessions(true)
	if err != nil {
		result.Notice = "worktree cleanup: " + err.Error()
		return
	}
	for _, other := range sessions {
		if other.Cwd == sess.Cwd {
			result.Notice = "worktree kept (used by another session): " + sess.Cwd
			return
		}
	}
	base, err := groupBase(l.runtime.Store, sess.Group)
	if err != nil {
		result.Notice = "worktree cleanup: " + err.Error()
		return
	}
	removed, err := l.runtime.Git.RemoveWorktreeIfClean(sess.WorktreeRepo, sess.Cwd, sess.WorktreeBranch, base)
	if err != nil {
		result.Notice = "worktree cleanup: " + err.Error()
	} else if !removed {
		result.Notice = "worktree kept (has work): " + sess.Cwd
	}
}

// EndAfterTurnResult names what EndAfterTurn did, so the manager can mirror
// it in memory without reading the rows back.
type EndAfterTurnResult struct {
	Archived bool
	Cleared  bool
	Action   string
	Sessions []store.Session
}

// EndAfterTurn archives or kills a session whose turn ended after it asked
// for that, taking the same steps the archive and kill keys take. A request
// the row no longer carries, or a session that started a new turn since the
// pass that reported it, is left alone and returns an empty Action.
func (l *Lifecycle) EndAfterTurn(id string) (EndAfterTurnResult, error) {
	sessions, err := l.PrepareAfterTurn(id)
	if err != nil || len(sessions) == 0 {
		return EndAfterTurnResult{}, err
	}
	return l.EndPreparedAfterTurn(sessions)
}

// Capture borrows the same bound resources and operation policies with an
// independently supplied configuration and snapshot writer for one dispatch.
// The caller owns copying configuration values it may later mutate.
func (l *Lifecycle) Capture(cfg config.Config, snapshot func(string, string) error) *Lifecycle {
	captured := *l
	captured.runtime.Config = cfg
	captured.runtime.Snapshot = snapshot
	return &captured
}

// Failed launches must not overwrite the screen saved when the row was archived.
func (l *Lifecycle) stopFailedLaunch(sess store.Session, announced bool) (store.Session, error) {
	if l.runtime.Driver.Exists(sess.ID) {
		if err := l.killPane(sess.ID); err != nil {
			return sess, err
		}
	}
	hookErr := l.runtime.Hooks.Remove(sess.ID)
	previous := sess.Status
	statusErr := l.runtime.Store.UpdateStatus(sess.ID, status.Dead)
	if statusErr == nil {
		sess.Status = status.Dead
		if announced {
			l.emitRollback(sess, previous)
		}
	}
	return sess, errors.Join(hookErr, statusErr)
}

func (l *Lifecycle) stop(sess store.Session, reason string, capture bool) (store.Session, error) {
	if err := l.requireHooks(); err != nil {
		return store.Session{}, err
	}
	if l.runtime.Driver.Exists(sess.ID) {
		if capture {
			if pane, err := l.runtime.Driver.CapturePane(sess.ID); err == nil && pane != "" {
				if err := l.runtime.Snapshot(sess.ID, pane); err != nil {
					return store.Session{}, err
				}
			}
		}
		if err := l.runtime.Driver.Kill(sess.ID); err != nil {
			return store.Session{}, err
		}
	}
	if err := l.runtime.Hooks.Remove(sess.ID); err != nil {
		return store.Session{}, err
	}
	previous, err := l.runtime.Store.SwapStatus(sess.ID, status.Dead)
	if err != nil {
		return store.Session{}, err
	}
	sess.Status = status.Dead
	l.emitKilled(sess, reason, previous)
	return sess, nil
}

func (l *Lifecycle) archiveSession(request ArchiveRequest) (Session, error) {
	callerID, targetID, archived, words := request.CallerID, request.TargetID, request.Archived, request.Words
	runtime := runtime{cfg: l.runtime.Config, words: words, store: l.runtime.Store, driver: l.runtime.Driver}
	if _, err := runtime.optionalCaller(callerID); err != nil {
		return Session{}, err
	}
	target, err := runtime.agent(targetID)
	if err != nil {
		return Session{}, err
	}
	if !archived {
		if err := runtime.store.SetArchived(target.ID, false); err != nil {
			return Session{}, err
		}
		target.Archived = false
		l.emitArchived(target, lifecyclehook.ReasonAgent, false)
		return runtime.sessionInfo(target, runtime.driver.Exists(target.ID), false), nil
	}
	rows, err := runtime.store.ListSessions(true)
	if err != nil {
		return Session{}, err
	}
	tree := store.SessionTree(rows, target.ID)
	if len(tree) == 0 {
		return Session{}, store.ErrSessionGone
	}
	if request.Confirmed != nil && !confirmedSessionIDs(tree, request.Confirmed) {
		return Session{}, fmt.Errorf("sessions changed since confirmation; review the selection and try again")
	}
	if request.RequireScope && callerID == "" && request.Confirmed == nil && !request.Subtree {
		for _, row := range tree[1:] {
			if !l.IsShellTool(row.Tool) {
				return Session{}, fmt.Errorf("archive includes nested agents; pass --subtree to archive them")
			}
		}
	}
	for _, row := range tree {
		if row.ID == callerID {
			return Session{}, fmt.Errorf("a session archives itself with %s, which waits for this turn to end", words.ArchiveSelf)
		}
	}
	for _, row := range tree {
		if row.Archived || !runtime.driver.Exists(row.ID) {
			continue
		}
		if pane, err := runtime.driver.CapturePane(row.ID); err == nil && pane != "" {
			if err := l.runtime.Snapshot(row.ID, pane); err != nil {
				return Session{}, err
			}
		}
	}
	root, changed, err := runtime.store.ArchivePreparedTree(target.ID, callerID, tree)
	if err != nil {
		return Session{}, err
	}
	l.emitArchiveSelection(changed, true, lifecyclehook.ReasonAgent)
	return runtime.sessionInfo(root, runtime.driver.Exists(root.ID), false), nil
}

func (l *Lifecycle) PrepareAfterTurn(id string) ([]store.Session, error) {
	rows, err := l.runtime.Store.ListSessions(true)
	if err != nil {
		return nil, err
	}
	tree := store.SessionTree(rows, id)
	if len(tree) == 0 || tree[0].AfterTurn == "" || !slices.Contains(status.Resting, tree[0].Status) {
		return nil, nil
	}
	if tree[0].AfterTurn == store.AfterTurnArchive {
		return tree, nil
	}
	return DirectTerminalSelection(tree[0], rows, l.IsShellTool), nil
}

func (l *Lifecycle) EndPreparedAfterTurn(sessions []store.Session) (EndAfterTurnResult, error) {
	if len(sessions) == 0 {
		return EndAfterTurnResult{}, nil
	}
	if err := l.requireHooks(); err != nil {
		return EndAfterTurnResult{}, err
	}
	request := sessions[0]
	id := request.ID
	current, err := l.PrepareAfterTurn(id)
	if err != nil || len(current) == 0 {
		return EndAfterTurnResult{}, err
	}
	sess := current[0]
	if sess.AfterTurn != request.AfterTurn || !sess.AfterTurnAt.Equal(request.AfterTurnAt) {
		return EndAfterTurnResult{}, nil
	}
	result := EndAfterTurnResult{Action: sess.AfterTurn}
	var operationErr error
	if sess.AfterTurn == store.AfterTurnArchive {
		// A later poll must not re-prepare this request against a larger
		// tree, including when the first attempt stopped only some panes.
		var archived ArchiveResult
		archived, operationErr = l.ArchiveForHuman(ArchiveSelection{RootID: id, Sessions: sessions, Reason: lifecyclehook.ReasonAfterTurn})
		result.Sessions = archived.Sessions
		result.Archived = archived.Archived
	} else {
		if !SameSessionIDs(current, sessions) {
			return EndAfterTurnResult{}, fmt.Errorf("sessions changed after the turn ended")
		}
		for _, each := range current {
			killed, err := l.kill(each, lifecyclehook.ReasonAfterTurn)
			if err != nil {
				return result, err
			}
			result.Sessions = append(result.Sessions, killed)
		}
	}
	cleared, err := l.runtime.Store.ClearAfterTurnRequest(id, request.AfterTurn, request.AfterTurnAt)
	if err != nil || !cleared {
		return result, errors.Join(operationErr, err)
	}
	result.Cleared = true
	for i := range result.Sessions {
		if result.Sessions[i].ID == id {
			result.Sessions[i].AfterTurn, result.Sessions[i].AfterTurnAt = "", time.Time{}
		}
	}
	return result, operationErr
}
