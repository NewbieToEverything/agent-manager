package sessioncmd

import (
	"errors"
	"fmt"
	"time"

	"github.com/YoanWai/agent-manager/internal/conversation"
	"github.com/YoanWai/agent-manager/internal/git"
	"github.com/YoanWai/agent-manager/internal/store"
)

// Kill stops a session's pane and leaves its row dead, keeping the last
// screen so the manager can still show it and a revive can resume the
// conversation it held.
func (s *Sessions) Kill(sessionID, targetID string) (Session, error) {
	runtime, err := s.open()
	if err != nil {
		return Session{}, err
	}
	defer runtime.Close()
	if _, err := runtime.optionalCaller(sessionID); err != nil {
		return Session{}, err
	}
	target, err := runtime.agent(targetID)
	if err != nil {
		return Session{}, err
	}
	if target.ID == sessionID {
		return Session{}, fmt.Errorf("a session kills itself with %s, which waits for this turn to end", runtime.words.KillSelf)
	}
	lifecycle, err := s.lifecycle(runtime, nil)
	if err != nil {
		return Session{}, err
	}
	// Some CLIs keep the conversation they are on only while they run,
	// and no manager screen may be open to have followed it.
	var followErr error
	if tool, known := runtime.cfg.CLIs[target.Tool]; known && runtime.driver.Exists(target.ID) {
		target, followErr = FollowConversation(runtime.store, lifecycle.runtime.Hooks, &conversation.Reader{}, target, tool)
	}
	killed, err := lifecycle.Kill(target)
	if err != nil {
		return Session{}, err
	}
	if followErr != nil {
		return Session{}, fmt.Errorf("killed %s, but could not read which conversation it was on: %w", target.Name, followErr)
	}
	return runtime.sessionInfo(killed, false, false), nil
}

// Deletion is a session Delete removed, and why its worktree stayed when it
// did.
type Deletion struct {
	Session
	Notice string `json:"notice,omitempty" jsonschema:"why the session's worktree stayed on disk, when it did"`
}

// Delete removes a session the way the delete key does, its terminals,
// worktree and am/ branch included. A worktree with unsaved work, or one
// another session uses, stays with its branch, and the notice says so.
func (s *Sessions) Delete(sessionID, targetID string) (Deletion, error) {
	runtime, err := s.open()
	if err != nil {
		return Deletion{}, err
	}
	defer runtime.Close()
	caller, err := runtime.optionalCaller(sessionID)
	if err != nil {
		return Deletion{}, err
	}
	target, err := runtime.agent(targetID)
	if err != nil {
		return Deletion{}, err
	}
	if target.ID == sessionID || (caller.ParentID != "" && caller.ParentID == target.ID) {
		return Deletion{}, fmt.Errorf("a session cannot delete itself; end it with %s or %s, which wait for this turn to end", runtime.words.ArchiveSelf, runtime.words.KillSelf)
	}
	sessions, err := runtime.store.ListSessions(true)
	if err != nil {
		return Deletion{}, err
	}
	selection := []store.Session{target}
	for _, sess := range sessions {
		if sess.ParentID == target.ID {
			selection = append(selection, sess)
		}
	}
	var gitDriver *git.Driver
	if target.WorktreeRepo != "" {
		if gitDriver, err = s.newGit(); err != nil {
			return Deletion{}, fmt.Errorf("cannot clean up %s's worktree: %w", target.Name, err)
		}
	}
	lifecycle, err := s.lifecycle(runtime, gitDriver)
	if err != nil {
		return Deletion{}, err
	}
	result, err := lifecycle.DeleteForHuman(DeleteSelection{Sessions: selection})
	if err != nil {
		return Deletion{}, err
	}
	return Deletion{Session: runtime.sessionInfo(target, false, false), Notice: result.Notice}, nil
}

// Revive relaunches a dead session under its old id, keeping its name,
// group and history, and resuming the conversation it held where the tool
// can.
func (s *Sessions) Revive(sessionID, targetID string) (Session, error) {
	return s.ReviveConversation(sessionID, targetID, "")
}

// ReviveConversation revives the target on conversation resume instead of
// the one its row holds, and keeps that conversation for later revives.
func (s *Sessions) ReviveConversation(sessionID, targetID, resume string) (Session, error) {
	runtime, err := s.open()
	if err != nil {
		return Session{}, err
	}
	defer runtime.Close()
	if _, err := runtime.optionalCaller(sessionID); err != nil {
		return Session{}, err
	}
	target, err := runtime.agent(targetID)
	if err != nil {
		return Session{}, err
	}
	lifecycle, err := s.lifecycle(runtime, nil)
	if err != nil {
		return Session{}, err
	}
	revived, err := lifecycle.ReviveConversation(target, PaneSize{}, resume)
	if err != nil {
		return Session{}, err
	}
	result := runtime.sessionInfo(revived.Session, true, false)
	result.Warning = revived.Warning
	return result, nil
}

// Archive takes the archive key's steps on a session and the terminals
// nested under it: it saves each one's last screen, stops them, and files
// them out of the active list. Restoring takes the restore key's steps and
// starts a stopped session again on the conversation it held.
func (s *Sessions) Archive(sessionID, targetID string, archived bool) (Session, error) {
	request := ArchiveRequest{CallerID: sessionID, TargetID: targetID, Archived: archived, Words: s.words}
	if s.archiveOwner != nil {
		return s.archiveOwner.Archive(request)
	}
	runtime, err := s.open()
	if err != nil {
		return Session{}, err
	}
	defer runtime.Close()
	lifecycle, err := s.lifecycle(runtime, nil)
	if err != nil {
		return Session{}, err
	}
	return lifecycle.SetArchivedForSession(request.CallerID, request.TargetID, request.Archived, request.Words)
}

// AfterTurn is what the calling session left for the manager to do to it
// once its turn ends.
type AfterTurn struct {
	Pending      string `json:"pending,omitempty" jsonschema:"archive or kill, which the manager runs once this turn ends; empty when nothing is pending"`
	Replaced     string `json:"replaced,omitempty" jsonschema:"the action this call replaced"`
	Canceled     string `json:"canceled,omitempty" jsonschema:"the action this call withdrew"`
	ManagerAwake bool   `json:"manager_awake" jsonschema:"whether Agent Manager is running; it carries the action out, so while it is closed the action waits for it to open"`
}

// EndAfterTurn asks the manager to archive or kill the calling session once
// the turn making this call ends. Ending it now would cut off the reply the
// agent is still writing, and the agent cannot outlive its own kill to
// finish the bookkeeping, so the manager does it.
func (s *Sessions) EndAfterTurn(sessionID, action string) (AfterTurn, error) {
	return s.changeAfterTurn(sessionID, action)
}

// CancelAfterTurn withdraws whichever end the calling session has pending.
func (s *Sessions) CancelAfterTurn(sessionID string) (AfterTurn, error) {
	return s.changeAfterTurn(sessionID, "")
}

// The read naming the action we replaced or canceled belongs under the
// same lock as the write. An end already in progress cannot be withdrawn.
func (s *Sessions) changeAfterTurn(sessionID, action string) (AfterTurn, error) {
	runtime, err := s.open()
	if err != nil {
		return AfterTurn{}, err
	}
	defer runtime.Close()
	if err := validSession(sessionID); err != nil {
		return AfterTurn{}, err
	}
	release, err := runtime.store.LockSessionRun(sessionID)
	if err != nil {
		return AfterTurn{}, err
	}
	defer release()
	self, err := runtime.caller(sessionID)
	if err != nil {
		return AfterTurn{}, err
	}
	if runtime.cfg.IsTool(self.Tool) {
		return AfterTurn{}, errors.New("this session is a terminal, which has no turns to end")
	}
	now := time.Now()
	awake, err := runtime.managerAwake(now)
	if err != nil {
		return AfterTurn{}, err
	}
	result := AfterTurn{Pending: action, ManagerAwake: awake}
	if action == "" {
		if self.AfterTurn != "" {
			err = runtime.store.ClearAfterTurn(self.ID)
			result.Canceled = self.AfterTurn
		}
	} else {
		err = runtime.store.RequestAfterTurn(self.ID, action, now)
		if self.AfterTurn != action {
			result.Replaced = self.AfterTurn
		}
	}
	if err != nil {
		return AfterTurn{}, err
	}
	return result, nil
}
