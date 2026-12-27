package sessioncmd

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/YoanWai/agent-manager/internal/store"
)

// Reordered is where a session or group stands among its siblings after a
// reorder.
type Reordered struct {
	Kind     string `json:"kind" jsonschema:"session or group"`
	Target   string `json:"target" jsonschema:"the session id or group path that moved"`
	Position int    `json:"position" jsonschema:"0-based place among its siblings, in the order the list shows them"`
	Siblings int    `json:"siblings" jsonschema:"how many rows share its level, itself included"`
}

// Reorder moves a session or a group among its siblings and persists the
// order, the way K and J do: delta steps of one row when to is negative,
// otherwise to the 0-based position to. A session counts its unarchived
// siblings under the same group and parent, and a group its unarchived
// siblings, as the active list shows them.
func (s *Sessions) Reorder(sessionID, target string, delta, to int) (Reordered, error) {
	target = strings.TrimSpace(target)
	runtime, err := s.open()
	if err != nil {
		return Reordered{}, err
	}
	defer runtime.Close()
	if _, err := runtime.optionalCaller(sessionID); err != nil {
		return Reordered{}, err
	}
	if _, err := runtime.store.Get(target); err == nil {
		placed, err := runtime.store.ReorderSession(target, delta, to)
		return reordered("session", target, placed), err
	} else if !errors.Is(err, sql.ErrNoRows) {
		return Reordered{}, err
	}
	path := strings.Trim(target, "/")
	if path == "" {
		return Reordered{}, errors.New("the root group stays at the top of the list")
	}
	placed, err := runtime.store.ReorderGroup(path, delta, to)
	if errors.Is(err, store.ErrGroupNotFound) {
		return Reordered{}, fmt.Errorf("%q is neither a session id nor a group; call %s or %s for current ones", target, runtime.words.ListSessions, runtime.words.ListGroups)
	}
	return reordered("group", path, placed), err
}

func reordered(kind, target string, placed store.Placement) Reordered {
	return Reordered{Kind: kind, Target: target, Position: placed.Position, Siblings: placed.Siblings}
}

// FormatReordered is the one line a reorder prints.
func FormatReordered(result Reordered) string {
	return fmt.Sprintf("%s %s now at position %d of %d", result.Kind, result.Target, result.Position, result.Siblings)
}
