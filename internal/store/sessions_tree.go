package store

func SessionTree(rows []Session, rootID string) []Session {
	byParent := make(map[string][]Session)
	var root Session
	for _, row := range rows {
		if row.ID == rootID {
			root = row
		} else if row.ParentID != "" {
			byParent[row.ParentID] = append(byParent[row.ParentID], row)
		}
	}
	if root.ID == "" {
		return nil
	}
	tree := []Session{root}
	for i := 0; i < len(tree); i++ {
		tree = append(tree, byParent[tree[i].ID]...)
	}
	return tree
}
