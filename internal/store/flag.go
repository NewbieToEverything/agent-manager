package store

import "github.com/YoanWai/agent-manager/internal/status"

// clearFlag drops a hand-set flag and the status it showed, which the poller
// would otherwise read as a turn waiting on the user. SQLite evaluates every
// assignment against the row as it was.
const clearFlag = `status = CASE WHEN flagged = 1 AND status = '` + status.Flagged + `' THEN '` + status.Idle + `' ELSE status END, flagged = 0`

// AgentStatus is the status without a hand-set flag, which shows waiting over
// an agent at rest.
func (s Session) AgentStatus() string {
	if s.Flagged && s.Status == status.Flagged {
		return status.Idle
	}
	return s.Status
}

// Flag atomically marks a session as one to come back to if its stored
// status is still idle. A newer status or an archive makes the operation a
// no-op. last_status_at stays, because HandoffFrom reads it as the last time
// the agent itself was seen.
func (s *Store) Flag(id string) error {
	res, err := s.db.Exec(
		`UPDATE sessions SET status = ?, flagged = 1 WHERE id = ? AND status = ? AND archived = 0`,
		status.Flagged, id, status.Idle)
	if err != nil {
		return err
	}
	return s.requireRowOrNoop(res, id)
}
