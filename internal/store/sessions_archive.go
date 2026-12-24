package store

import "fmt"

// ArchivePreparedTree does not operate on panes. It commits the exact tree
// for which its caller prepared snapshots, or rejects a changed selection.
func (s *Store) ArchivePreparedTree(rootID, callerID string, prepared []Session) (Session, []Session, error) {
	rows, changed, err := s.archivePrepared(rootID, callerID, "", prepared)
	if err != nil {
		return Session{}, nil, err
	}
	return rows[0], changed, nil
}

// ArchivePreparedSelection commits a confirmed interactive selection.
func (s *Store) ArchivePreparedSelection(rootID, group string, prepared []Session) ([]Session, []Session, error) {
	return s.archivePrepared(rootID, "", group, prepared)
}

func (s *Store) archivePrepared(rootID, callerID, group string, prepared []Session) ([]Session, []Session, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	rows, err := listSessions(tx, true)
	if err != nil {
		return nil, nil, err
	}
	current, err := CheckSessionSelection(rows, rootID, group, prepared, false)
	if err != nil {
		return nil, nil, err
	}
	var changed []Session
	changedIDs := map[string]bool{}
	for _, row := range current {
		if row.ID == callerID {
			return nil, nil, fmt.Errorf("session archive would include the caller; use the delayed self-archive command")
		}
		if !row.Archived {
			if _, err := tx.Exec(`UPDATE sessions SET archived = 1 WHERE id = ?`, row.ID); err != nil {
				return nil, nil, err
			}
			changedIDs[row.ID] = true
		}
	}
	if group != "" {
		if _, err := tx.Exec(`UPDATE groups SET archived = 1 WHERE name = ? OR substr(name, 1, length(?) + 1) = ? || '/'`, group, group, group); err != nil {
			return nil, nil, err
		}
	}
	if len(changedIDs) > 0 {
		rows, err := listSessions(tx, true)
		if err != nil {
			return nil, nil, err
		}
		fresh := make(map[string]Session, len(rows))
		for _, row := range rows {
			fresh[row.ID] = row
		}
		for i, row := range current {
			current[i] = fresh[row.ID]
			if changedIDs[row.ID] && current[i].Archived {
				changed = append(changed, current[i])
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return current, changed, nil
}

// CheckSessionSelection compares confirmed IDs, parent edges, groups and archive
// flags against one complete inventory. Status can change while panes stop.
func CheckSessionSelection(rows []Session, rootID, group string, expected []Session, archivedOnly bool) ([]Session, error) {
	initial := make(map[string]Session, len(expected))
	for _, row := range expected {
		initial[row.ID] = row
	}
	current := rows
	if rootID != "" {
		current = SessionTree(rows, rootID)
		if len(current) == 0 {
			return nil, ErrSessionGone
		}
	}
	var matched []Session
	conflict := fmt.Errorf("sessions changed since confirmation; review the selection and try again")
	for _, row := range current {
		old, ok := initial[row.ID]
		if group != "" && !inSubtree(row.Group, group) || archivedOnly && !row.Archived {
			continue
		}
		if rootID == "" && group == "" && !ok {
			continue
		}
		if !ok || row.ParentID != old.ParentID || row.Group != old.Group || row.Archived != old.Archived {
			return nil, conflict
		}
		matched = append(matched, row)
	}
	if len(matched) != len(expected) {
		return nil, conflict
	}
	return matched, nil
}
