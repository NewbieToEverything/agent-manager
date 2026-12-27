// Package agentsession finds the conversation an agent CLI keeps for a
// session the manager launched, for the CLIs that do not accept a chosen id
// at launch. Revive resumes that exact id instead of the working directory's
// most recent conversation, which is the wrong one whenever sessions share a
// directory. Where a CLI keeps its conversations is its own folder's to say.
// This package holds the contract they answer and the reading they share.
package agentsession

import "time"

// ClockSlack absorbs small differences between the manager's launch clock
// and the filesystem timestamp on the store entry the CLI writes.
const ClockSlack = 10 * time.Second

// Store finds a session's conversation among those its CLI keeps.
type Store interface {
	// Capture returns the conversation the CLI started for a session
	// started as launch at or after launchedAt. claimed holds ids already bound
	// to other sessions, so two sessions started in one directory do not
	// capture the same conversation. terminal is the tty device of the
	// session's pane, for a CLI that records which conversation each terminal
	// runs. ok is false when no confident match exists yet; the caller
	// retries on the next poll.
	Capture(launch Launch, launchedAt time.Time, claimed map[string]bool, terminal string) (id string, ok bool)
	// Snapshot records every conversation the store holds for launch with its
	// last activity time, taken just before a relaunch pane starts.
	Snapshot(launch Launch) (map[string]int64, error)
	// Recapture returns the conversation a resumed session picked: the only
	// one whose activity outran the snapshot.
	Recapture(launch Launch, snapshot map[string]int64, claimed map[string]bool) (id string, ok bool)
}

// Recapture asks store which conversation a resumed session picked,
// admitting only conversations whose activity outruns the pre-launch
// snapshot: picking an existing conversation shows as activity after the
// snapshot, where a plain launch cutoff would also admit conversations merely
// predating the launch. A nil snapshot or several qualifying conversations
// refuses rather than guess.
func Recapture(store Store, launch Launch, snapshot map[string]int64, claimed map[string]bool) (string, bool) {
	if snapshot == nil {
		return "", false
	}
	return store.Recapture(launch, snapshot, claimed)
}

// Query is which of a CLI's conversations a Listing returns.
type Query struct {
	Env Env
	Cwd string
	// Since leaves out a conversation last written before it. Zero asks for
	// every one, which a snapshot has to record without gaps.
	Since time.Time
	// Claimed holds the ids to leave out.
	Claimed map[string]bool
}

// Listing is the Store of a CLI whose conversations all come from one list,
// ranked by when each was last written.
type Listing func(Query) ([]Candidate, error)

func (list Listing) Capture(launch Launch, launchedAt time.Time, claimed map[string]bool, _ string) (string, bool) {
	cands, err := list(Query{Env: launch.Env, Cwd: launch.Cwd, Since: launchedAt.Add(-ClockSlack), Claimed: claimed})
	if err != nil {
		return "", false
	}
	return Earliest(cands)
}

func (list Listing) Snapshot(launch Launch) (map[string]int64, error) {
	cands, err := list(Query{Env: launch.Env, Cwd: launch.Cwd})
	if err != nil {
		return nil, err
	}
	snapshot := make(map[string]int64, len(cands))
	for _, cand := range cands {
		snapshot[cand.ID] = cand.ModTime.UnixNano()
	}
	return snapshot, nil
}

func (list Listing) Recapture(launch Launch, snapshot map[string]int64, claimed map[string]bool) (string, bool) {
	cands, err := list(Query{Env: launch.Env, Cwd: launch.Cwd, Claimed: claimed})
	if err != nil {
		return "", false
	}
	matched := cands[:0]
	for _, cand := range cands {
		if AfterSnapshot(snapshot, cand.ID, cand.ModTime.UnixNano()) {
			matched = append(matched, cand)
		}
	}
	return Only(matched)
}

// AfterSnapshot reports whether the conversation's activity postdates what
// the pre-launch snapshot recorded: a conversation the snapshot never saw
// was minted since, and a seen one must have moved since it was recorded.
func AfterSnapshot(snapshot map[string]int64, id string, activity int64) bool {
	prev, seen := snapshot[id]
	return !seen || activity > prev
}

// Candidate is a store entry that could be the session's conversation,
// ranked by write time so the earliest one created after launch wins.
type Candidate struct {
	ID      string
	ModTime time.Time
}

// Earliest returns the id of the oldest candidate, i.e. the first
// conversation written after the session launched.
func Earliest(cands []Candidate) (string, bool) {
	if len(cands) == 0 {
		return "", false
	}
	best := cands[0]
	for _, c := range cands[1:] {
		if c.ModTime.Before(best.ModTime) {
			best = c
		}
	}
	return best.ID, true
}

// Only returns the id of a lone candidate.
func Only(cands []Candidate) (string, bool) {
	if len(cands) != 1 {
		return "", false
	}
	return cands[0].ID, true
}
