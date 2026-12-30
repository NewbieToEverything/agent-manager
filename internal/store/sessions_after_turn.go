package store

import (
	"time"

	"github.com/YoanWai/agent-manager/internal/status"
)

// RequestAfterTurn files action to run once the session's current turn
// ends. The caller is mid-turn, so the row is stamped working with it: a
// resting status the poll has yet to move off would otherwise read as the
// end of a turn still running.
func (s *Store) RequestAfterTurn(id, action string, at time.Time) error {
	res, err := s.db.Exec(
		`UPDATE sessions SET after_turn = ?, after_turn_at = ?, status = ?, last_status_at = ? WHERE id = ?`,
		action, encodeTime(at), status.Working, encodeTime(at), id)
	if err != nil {
		return err
	}
	return requireRow(res, id)
}

func (sess Session) StaleAfterTurn() bool {
	return sess.AfterTurn != "" && sess.AfterTurnAt.Before(sess.LaunchTime())
}

func (s *Store) ClearAfterTurn(id string) error {
	res, err := s.db.Exec(`UPDATE sessions SET after_turn = '', after_turn_at = 0 WHERE id = ?`, id)
	if err != nil {
		return err
	}
	return requireRow(res, id)
}

// ClearStaleAfterTurn must not withdraw a request filed by the new
// launch since the poller listed the old one.
func (s *Store) ClearStaleAfterTurn(sess Session) error {
	res, err := s.db.Exec(
		`UPDATE sessions SET after_turn = '', after_turn_at = 0 WHERE id = ? AND after_turn_at = ?`,
		sess.ID, encodeTime(sess.AfterTurnAt))
	if err != nil {
		return err
	}
	return s.requireRowOrNoop(res, sess.ID)
}

// CompleteAfterTurn retires inputs meant only for the launch that ended.
// A canceled or stale request leaves them alone. Inbox messages belong
// to the session and still wait for it when it comes back.
func (s *Store) CompleteAfterTurn(sess Session) (Session, error) {
	_, err := s.db.Exec(
		`UPDATE sessions SET after_turn = '', after_turn_at = 0, pending_inputs = '[]', pending_claimed = 0,
		 archived = archived OR ? WHERE id = ? AND agent_launched_at = ?`,
		sess.AfterTurn == AfterTurnArchive, sess.ID, encodeTime(sess.AgentLaunchedAt))
	if err != nil {
		return Session{}, err
	}
	return s.RequireSession(sess.ID)
}
