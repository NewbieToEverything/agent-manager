package sessioncmd

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/YoanWai/agent-manager/internal/agentsession"
	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/launch"
	"github.com/YoanWai/agent-manager/internal/store"
	"github.com/YoanWai/agent-manager/internal/tmux"
)

// resumeOverride is a conversation a revive was asked to resume in place of
// the one the row holds. The zero value leaves the stored conversation.
type resumeOverride struct {
	id string
}

// checkReviveResume admits a conversation the target's tool can resume by
// id, saved where the target runs, and held by no other row of that tool.
// The target's own conversation passes.
func checkReviveResume(st *store.Store, sess store.Session, tool config.Tool, resume string) (resumeOverride, error) {
	resume = strings.TrimSpace(resume)
	if resume == "" {
		return resumeOverride{}, nil
	}
	if !agentsession.ValidSessionID(resume) {
		return resumeOverride{}, fmt.Errorf("resume %q is not a conversation id", resume)
	}
	if tool.ResumeByIDCommand == "" {
		return resumeOverride{}, fmt.Errorf("%s cannot resume a conversation by id", sess.Tool)
	}
	if err := st.ConversationFreeExcept(sess.Tool, resume, sess.ID); err != nil {
		return resumeOverride{}, err
	}
	profile, err := st.LaunchEnv(sess.Environment)
	if err != nil {
		return resumeOverride{}, err
	}
	env := agentsession.Env(launch.Variables(profile, tool))
	saved, err := agentsession.Saved(tool.SessionStore, tool.SessionReport, resume, agentsession.Launch{Cwd: sess.Cwd, Env: env, Profile: sess.Choice.Profile})
	if err != nil && !errors.Is(err, agentsession.ErrNoStore) {
		return resumeOverride{}, fmt.Errorf("cannot check conversation %s: %w", resume, err)
	}
	if err == nil && !saved {
		return resumeOverride{}, fmt.Errorf("%s has no conversation %s saved in %s", sess.Tool, resume, sess.Cwd)
	}
	return resumeOverride{id: resume}, nil
}

// refuseRunningPane keeps an override from typing a command into a pane
// whose agent is still up, which the relaunch inside that pane refuses too.
func refuseRunningPane(driver *tmux.Driver, sess store.Session) error {
	if !driver.Exists(sess.ID) {
		return nil
	}
	running, err := AgentRunning(driver, sess.ID)
	if err != nil {
		return err
	}
	if running {
		return fmt.Errorf("session %s is still running; revive brings back an agent that exited", sess.Name)
	}
	return nil
}

// conversation is the conversation a revive command resumes.
func (o resumeOverride) conversation(stored string) string {
	if o.id != "" {
		return o.id
	}
	return stored
}

// adopt records the chosen conversation under the launch the revive just
// stamped, so later revives resume it too. A revive that chose nothing, or
// chose the conversation the row already holds, writes nothing.
func (o resumeOverride) adopt(st *store.Store, sess store.Session, launchedAt time.Time) (store.Session, error) {
	if o.id == "" || o.id == sess.AgentSessionID {
		return sess, nil
	}
	if err := st.AdoptRevivedConversation(sess.ID, sess.Tool, o.id, store.LaunchStamp(launchedAt)); err != nil {
		return sess, fmt.Errorf("record conversation %s for %s: %w", o.id, sess.Name, err)
	}
	stored, err := st.Get(sess.ID)
	if err != nil {
		return sess, err
	}
	stored.Status = sess.Status
	return stored, nil
}
