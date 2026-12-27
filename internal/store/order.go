package store

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Placement is where a reorder left a row among the unarchived rows at its
// level, counted from 0.
type Placement struct {
	Position, Siblings int
}

// levelRow is one row of a level, in the level's order.
type levelRow struct {
	key    string
	hidden bool
}

// placeRow moves key among the rows that are not hidden, delta rows along
// when to is negative and to position to otherwise. Hidden rows keep their
// slots, so a move always shows.
func placeRow(rows []levelRow, key string, delta, to int, what string) (Placement, error) {
	var slots []int
	var shown []levelRow
	for slot, row := range rows {
		if !row.hidden {
			slots, shown = append(slots, slot), append(shown, row)
		}
	}
	current := slices.IndexFunc(shown, func(row levelRow) bool { return row.key == key })
	if current < 0 {
		return Placement{}, errArchivedRow(what, key)
	}
	target := to
	if to < 0 {
		target = current + delta
	}
	switch {
	case to >= len(shown):
		return Placement{}, fmt.Errorf("position %d is past the last of the %d %ss at its level; positions start at 0", to, len(shown), what)
	case target < 0:
		return Placement{}, fmt.Errorf("%s already at the top of its level", what)
	case target >= len(shown):
		return Placement{}, fmt.Errorf("%s already at the bottom of its level", what)
	}
	moved := shown[current]
	shown = slices.Insert(slices.Delete(shown, current, current+1), target, moved)
	for i, slot := range slots {
		rows[slot] = shown[i]
	}
	return Placement{Position: target, Siblings: len(shown)}, nil
}

func errArchivedRow(what, key string) error {
	return fmt.Errorf("%s %s is archived; restore it before reordering", what, key)
}

// ReorderSession moves a session among the unarchived sessions sharing its
// group and parent, delta rows along when to is negative and to position to
// otherwise, in one transaction.
func (s *Store) ReorderSession(id string, delta, to int) (Placement, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Placement{}, err
	}
	defer tx.Rollback()
	siblings, err := levelRows(tx, `SELECT sibling.id, sibling.archived FROM sessions sibling
		JOIN sessions moved ON moved.group_name = sibling.group_name AND moved.parent_id = sibling.parent_id
		WHERE moved.id = ? ORDER BY sibling.sort_order, sibling.created_at`, id)
	if err != nil {
		return Placement{}, err
	}
	if len(siblings) == 0 {
		return Placement{}, fmt.Errorf("session %s: %w", id, ErrSessionGone)
	}
	placed, err := placeRow(siblings, id, delta, to, "session")
	if err != nil {
		return Placement{}, err
	}
	ids := make([]string, len(siblings))
	for i, sibling := range siblings {
		ids[i] = sibling.key
	}
	if err := writeSessionOrder(tx, ids); err != nil {
		return Placement{}, err
	}
	return placed, tx.Commit()
}

func levelRows(q rowsQuerier, query string, args ...any) ([]levelRow, error) {
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var level []levelRow
	for rows.Next() {
		var row levelRow
		if err := rows.Scan(&row.key, &row.hidden); err != nil {
			return nil, err
		}
		level = append(level, row)
	}
	return level, rows.Err()
}

// SwapSessionOrder exchanges two sessions in the same group. The caller can
// choose visible siblings even when filtered sessions sit between them.
func (s *Store) SwapSessionOrder(id, targetID string) error {
	sess, err := s.Get(id)
	if err != nil {
		return err
	}
	target, err := s.Get(targetID)
	if err != nil {
		return err
	}
	if sess.Group != target.Group || sess.ParentID != target.ParentID {
		return fmt.Errorf("sessions %s and %s are not siblings", id, targetID)
	}

	ids, err := siblingOrder(s.db, sess.Group, sess.ParentID)
	if err != nil {
		return err
	}
	current, targetIndex := slices.Index(ids, id), slices.Index(ids, targetID)
	if current < 0 || targetIndex < 0 {
		return fmt.Errorf("session order changed while reordering")
	}
	ids[current], ids[targetIndex] = ids[targetIndex], ids[current]
	return s.persistSessionOrder(ids)
}

// PlaceSessionBefore moves a session in beside another one, into its group
// and under its parent, and orders it right ahead of it, in one transaction.
func (s *Store) PlaceSessionBefore(id, beforeID string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var group, parentID string
	err = tx.QueryRow(`SELECT group_name, parent_id FROM sessions WHERE id = ?`, beforeID).Scan(&group, &parentID)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("session %s: %w", beforeID, ErrSessionGone)
	}
	if err != nil {
		return err
	}
	if err := placeSession(tx, id, group, parentID); err != nil {
		return err
	}
	ids, err := siblingOrder(tx, group, parentID)
	if err != nil {
		return err
	}
	ordered := make([]string, 0, len(ids))
	for _, sibling := range ids {
		if sibling == beforeID {
			ordered = append(ordered, id)
		}
		if sibling != id {
			ordered = append(ordered, sibling)
		}
	}
	if err := writeSessionOrder(tx, ordered); err != nil {
		return err
	}
	return tx.Commit()
}

// rowsQuerier is the read half of database/sql, satisfied by both *sql.DB
// and *sql.Tx.
type rowsQuerier interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

// siblingOrder lists the sessions sharing a group and parent, in the order
// the list shows them.
func siblingOrder(q rowsQuerier, group, parentID string) ([]string, error) {
	rows, err := q.Query(
		`SELECT id FROM sessions WHERE group_name = ? AND parent_id = ?
		 ORDER BY sort_order, created_at`, group, parentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) persistSessionOrder(ids []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := writeSessionOrder(tx, ids); err != nil {
		return err
	}
	return tx.Commit()
}

func writeSessionOrder(ex executor, ids []string) error {
	for i, id := range ids {
		if _, err := ex.Exec(`UPDATE sessions SET sort_order = ? WHERE id = ?`, i, id); err != nil {
			return err
		}
	}
	return nil
}

// ReorderGroup moves a group among the unarchived groups sharing its parent
// path, delta rows along when to is negative and to position to otherwise, in
// one transaction.
func (s *Store) ReorderGroup(path string, delta, to int) (Placement, error) {
	if path == "" {
		return Placement{}, fmt.Errorf("cannot reorder the root group")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Placement{}, err
	}
	defer tx.Rollback()
	groups, err := levelRows(tx, `SELECT name, archived FROM groups ORDER BY sort_order, name`)
	if err != nil {
		return Placement{}, err
	}
	// A group made under an archived one carries no flag of its own.
	archived := make(map[string]bool, len(groups))
	for _, group := range groups {
		archived[group.key] = group.hidden
	}
	if EffectivelyArchived(archived, path) {
		return Placement{}, errArchivedRow("group", path)
	}
	var slots []int
	var siblings []levelRow
	for slot, group := range groups {
		if parentPath(group.key) == parentPath(path) {
			slots, siblings = append(slots, slot), append(siblings, group)
		}
	}
	if !slices.ContainsFunc(siblings, func(group levelRow) bool { return group.key == path }) {
		return Placement{}, ErrGroupNotFound
	}
	placed, err := placeRow(siblings, path, delta, to, "group")
	if err != nil {
		return Placement{}, err
	}
	for i, slot := range slots {
		groups[slot] = siblings[i]
	}
	names := make([]string, len(groups))
	for i, group := range groups {
		names[i] = group.key
	}
	if err := writeGroupOrder(tx, names); err != nil {
		return Placement{}, err
	}
	return placed, tx.Commit()
}

// SwapGroupOrder exchanges two groups with the same parent. siblingOrder
// materializes displayed ancestors so their manual order can persist too.
func (s *Store) SwapGroupOrder(path, targetPath string, siblingOrder ...string) error {
	if path == "" || targetPath == "" {
		return fmt.Errorf("cannot reorder the root group")
	}
	parent := parentPath(path)
	if parent != parentPath(targetPath) {
		return fmt.Errorf("groups %s and %s are not siblings", path, targetPath)
	}
	for _, sibling := range siblingOrder {
		if parentPath(sibling) != parent {
			return fmt.Errorf("group %s is not a sibling of %s", sibling, path)
		}
		if err := s.ensureGroup(sibling); err != nil {
			return err
		}
	}
	groups, err := s.Groups()
	if err != nil {
		return err
	}
	current, target := -1, -1
	for i, group := range groups {
		switch group.Name {
		case path:
			current = i
		case targetPath:
			target = i
		}
	}
	if current < 0 || target < 0 {
		return fmt.Errorf("group order changed while reordering")
	}
	groups[current], groups[target] = groups[target], groups[current]
	return s.persistGroupOrder(groups)
}

func parentPath(path string) string {
	if idx := strings.LastIndex(path, "/"); idx >= 0 {
		return path[:idx]
	}
	return ""
}

func (s *Store) persistGroupOrder(groups []Group) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	names := make([]string, len(groups))
	for i, group := range groups {
		names[i] = group.Name
	}
	if err := writeGroupOrder(tx, names); err != nil {
		return err
	}
	return tx.Commit()
}

func writeGroupOrder(ex executor, names []string) error {
	for i, name := range names {
		if _, err := ex.Exec(`UPDATE groups SET sort_order = ? WHERE name = ?`, i, name); err != nil {
			return err
		}
	}
	return nil
}
