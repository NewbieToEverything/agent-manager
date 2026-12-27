package rail

import (
	"github.com/YoanWai/agent-manager/internal/keybind"
	remote "github.com/YoanWai/agent-manager/internal/remote/value"
	"github.com/YoanWai/agent-manager/internal/ui/presentation"
	tea "github.com/charmbracelet/bubbletea"
)

func (m *Model) openMenu(selection Selection, x, y int, held bool) Decision {
	index := m.rowIndex(selection.key())
	if index < 0 {
		return Decision{Consumed: true}
	}
	previous := m.cursor
	m.cursor = index
	row := m.rows[index]
	title := groupLabel(row.group)
	switch row.kind {
	case SessionRow:
		title = sessionName(row.sess)
	case ConnectionRow:
		title = row.host
	}
	m.menu = rowMenu{
		active: true, held: held, pressed: -1, key: row.key(), title: presentation.EscapeControlsInline(title),
		items: m.rowMenuItems(row), anchorX: x, anchorY: y,
	}
	m.menu.index = m.menu.nextItem(-1, 1)
	return previewSelectionDecision(previous != index, row.selection())
}

// openCopyMenu opens the copy menu of the session row at index. atRow
// places it beside the row, for a key that has no pointer to anchor to.
func (m *Model) openCopyMenu(index, x, y int, atRow bool) Decision {
	if index < 0 || index >= len(m.rows) || m.rows[index].kind != SessionRow {
		return Decision{Consumed: true}
	}
	row := m.rows[index]
	m.menu = rowMenu{
		active: true, pressed: -1, key: row.key(), title: "Copy",
		items: copyMenuItems(row), anchorX: x, anchorY: y, atRow: atRow,
	}
	m.menu.index = m.menu.nextItem(-1, 1)
	return Decision{Consumed: true}
}

// copyMenuItems lists only the values the row has: a reply needs a live
// agent pane this manager reads, and the branch and conversation id are
// known for some sessions only. A remote id is written host::id, the form
// the MCP tools and the CLI take for a row on a connection.
func copyMenuItems(row treeRow) []menuItem {
	s := row.sess
	var items []menuItem
	if row.host == "" && !s.IsShell && !s.Elsewhere && s.Status != "dead" {
		items = append(items, menuItem{label: "Newest reply", action: CopyReply, key: "y"})
	}
	id := s.ID
	if row.host != "" {
		id = remote.Ref{Host: row.host, ID: s.ID}.String()
	}
	for _, entry := range []struct{ key, label, what, value string }{
		{"n", "Name", "name", s.Name},
		{"i", "Session id", "session id", id},
		{"d", "Directory", "directory", s.Cwd},
		{"b", "Worktree branch", "branch", s.Branch},
		{"c", "Conversation id", "conversation id", s.AgentSessionID},
	} {
		if entry.value != "" {
			items = append(items, menuItem{label: entry.label, action: CopyValue, key: entry.key,
				copy: Copy{What: entry.what, Value: entry.value, Session: s.Name}})
		}
	}
	return items
}

func (m Model) rowMenuItems(row treeRow) []menuItem {
	create := []menuItem{
		{label: "Quick prompt mode", action: Prompt},
		{label: "New session", action: NewSession},
		{label: "New terminal", action: NewTerminal},
	}
	editor := menuItem{label: "Open in editor", action: OpenEditor}
	manage := []menuItem{editor, {label: "Rename", action: RenameAction}, {label: "Move to group", action: MoveToGroup}}
	revive := menuItem{label: "Revive", action: Revive}
	kill := menuItem{label: "Kill", action: Kill, danger: true}
	remove := menuItem{label: "Delete", action: Delete, danger: true}
	connection := menuItem{label: "New connection", action: NewConnection}
	var copyEntry []menuItem
	if row.kind == SessionRow {
		copyEntry = []menuItem{{label: "Copy…", action: CopyMenu}}
	}
	if row.isRoot() {
		rootCreate := create
		var end []menuItem
		if m.showArchived {
			rootCreate = []menuItem{{label: "New session", action: NewSession}}
		} else {
			live, dead := m.groupLiveAndDead("")
			if dead {
				end = append(end, revive)
			}
			if live {
				end = append(end, kill)
			}
		}
		return menuSections(append(rootCreate, editor, menuItem{label: "Settings", action: OpenSettings}), end, []menuItem{connection})
	}
	if row.host != "" {
		if m.showArchived {
			create = []menuItem{{label: "New session", action: NewSession}}
		}
		return remoteMenuItems(row, create, append([]menuItem{connection}, m.reorderMenuItems(row)...), copyEntry, m.showArchived)
	}
	manage = append(manage, m.reorderMenuItems(row)...)
	if m.showArchived {
		return menuSections(manage, copyEntry, []menuItem{{label: "Restore", action: Restore}, remove})
	}
	if row.kind == GroupRow {
		live, dead := m.groupLiveAndDead(row.group)
		var end []menuItem
		if dead {
			end = append(end, revive)
		}
		end = append(end, m.archiveMenuItem())
		if live {
			end = append(end, kill)
		}
		return menuSections(create, manage, append(end, remove))
	}
	var keep []menuItem
	if label := markLabel(row.sess); label != "" {
		keep = append(keep, menuItem{label: label, action: MarkIdle})
	}
	if row.sess.AfterTurn != "" {
		keep = append(keep, menuItem{label: "Cancel " + row.sess.AfterTurn, action: CancelEnd})
	}
	if row.sess.Status == "dead" {
		return menuSections(manage, copyEntry, keep, []menuItem{revive, m.archiveMenuItem(), remove})
	}
	agent := copyEntry
	if !row.sess.IsShell {
		agent = []menuItem{
			{label: "Quick prompt mode", action: Prompt},
			copyEntry[0],
			{label: "Review changes", action: OpenReview},
			{label: "Fork", action: Fork},
			{label: "New terminal", action: NewTerminal},
		}
	}
	return menuSections(
		[]menuItem{{label: "Attach", action: Attach}},
		agent, manage, keep,
		[]menuItem{{label: "Restart", action: Restart}, m.archiveMenuItem(), kill, remove},
	)
}

// remoteMenuItems offers on a connection's rows only what reaches the
// remote host's CLI.
func remoteMenuItems(row treeRow, create, connections, copyEntry []menuItem, archived bool) []menuItem {
	group := menuItem{label: "New group", action: NewGroup}
	rename := []menuItem{{label: "Rename", action: RenameAction}}
	switch row.kind {
	case ConnectionRow:
		return menuSections(append(create, group),
			append([]menuItem{{label: "Edit connection", action: RenameAction}}, connections...),
			[]menuItem{{label: "Remove connection", action: Delete, danger: true}})
	case GroupRow:
		if archived {
			return menuSections(append(create, group), rename)
		}
		return menuSections(append(create, group), rename, []menuItem{{label: "Delete", action: Delete, danger: true}})
	}
	remove := menuItem{label: "Delete", action: Delete, danger: true}
	var move []menuItem
	if !row.sess.IsShell {
		move = []menuItem{{label: "Move to group", action: MoveToGroup}}
	}
	manage := append(rename, move...)
	if row.sess.Archived {
		return menuSections(manage, copyEntry, []menuItem{{label: "Restore", action: Restore}, remove})
	}
	kill := menuItem{label: "Kill", action: Kill, danger: true}
	if row.sess.IsShell {
		// The host archives, revives and moves agents only.
		if row.sess.Status == "dead" {
			return menuSections(rename, copyEntry, []menuItem{kill})
		}
		return menuSections([]menuItem{{label: "Attach", action: Attach}}, copyEntry, rename, []menuItem{kill})
	}
	archive := menuItem{label: "Archive", action: Archive}
	if row.sess.Status == "dead" {
		return menuSections(manage, copyEntry, []menuItem{{label: "Revive", action: Revive}}, []menuItem{archive, remove})
	}
	return menuSections(
		[]menuItem{{label: "Attach", action: Attach}},
		[]menuItem{{label: "Quick prompt mode", action: Prompt}, copyEntry[0], {label: "New terminal", action: NewTerminal}},
		manage,
		[]menuItem{archive, kill, remove},
	)
}

// reorderMenuItems offers the K and J steps the row can take from where it
// stands; openMenu has already put the cursor on it.
func (m Model) reorderMenuItems(row treeRow) []menuItem {
	if row.host != "" && row.kind != ConnectionRow {
		return nil
	}
	var items []menuItem
	if _, ok := m.visibleReorderTarget(row, -1); ok {
		items = append(items, menuItem{label: "Move up", action: MoveUp})
	}
	if _, ok := m.visibleReorderTarget(row, 1); ok {
		items = append(items, menuItem{label: "Move down", action: MoveDown})
	}
	return items
}

func menuSections(sections ...[]menuItem) []menuItem {
	var items []menuItem
	for _, section := range sections {
		if len(section) == 0 {
			continue
		}
		if len(items) > 0 {
			items = append(items, menuItem{})
		}
		items = append(items, section...)
	}
	return items
}

func (m Model) groupLiveAndDead(group string) (live, dead bool) {
	for _, session := range m.listedSessions() {
		if !InGroupSubtree(session.Group, group) {
			continue
		}
		if session.Status == "dead" {
			dead = true
		} else {
			live = true
		}
	}
	return live, dead
}

func (m Model) archiveMenuItem() menuItem {
	if m.showArchived {
		return menuItem{label: "Restore", action: Restore}
	}
	return menuItem{label: "Archive", action: Archive}
}

func (menu rowMenu) nextItem(index, step int) int {
	for next := index + step; next >= 0 && next < len(menu.items); next += step {
		if menu.items[next].label != "" {
			return next
		}
	}
	if index < 0 {
		return 0
	}
	return index
}

func markLabel(sess Session) string {
	if target := sess.markTarget(); target != "" {
		return "Mark " + target
	}
	return ""
}

func (m *Model) runMenuItem(index int) Decision {
	if index < 0 || index >= len(m.menu.items) || m.menu.items[index].label == "" {
		return Decision{Consumed: true}
	}
	item, menu := m.menu.items[index], m.menu
	m.menu = rowMenu{}
	rowIndex := m.rowIndex(menu.key)
	if rowIndex < 0 {
		return Decision{Consumed: true}
	}
	// The row can change under an open menu, and the action marks it by the
	// status it has now.
	if item.action == MarkIdle && item.label != markLabel(m.rows[rowIndex].sess) {
		return Decision{Consumed: true}
	}
	if item.action == CopyMenu {
		return m.openCopyMenu(rowIndex, menu.anchorX, menu.anchorY, menu.atRow)
	}
	previous := m.cursor
	m.cursor = rowIndex
	selected := m.rows[rowIndex].selection()
	decision := previewSelectionDecision(previous != rowIndex, selected)
	if item.action == MoveUp || item.action == MoveDown {
		delta := 1
		if item.action == MoveUp {
			delta = -1
		}
		reorder := m.requestReorder(delta)
		reorder.SelectionChanged, reorder.SelectionEffect, reorder.Selection = decision.SelectionChanged, decision.SelectionEffect, selected
		return reorder
	}
	decision.Intent = Intent{Kind: item.action, Target: selected, Copy: item.copy}
	return decision
}

func (m *Model) menuKey(msg tea.KeyMsg, ctx KeyContext) Decision {
	key := keybind.Normalize(msg.String())
	action, _ := ctx.ListKeys.ActionFor(key)
	switch {
	case key == "esc":
		m.menu = rowMenu{}
		return Decision{Consumed: true}
	case key == "enter" || key == "space":
		return m.runMenuItem(m.menu.index)
	}
	for index, item := range m.menu.items {
		if item.key != "" && item.key == key {
			return m.runMenuItem(index)
		}
	}
	switch {
	case key == "up" || action == keybind.Up:
		m.menu.index = m.menu.nextItem(m.menu.index, -1)
		return Decision{Consumed: true}
	case key == "down" || action == keybind.Down:
		m.menu.index = m.menu.nextItem(m.menu.index, 1)
		return Decision{Consumed: true}
	}
	if kind := actionKind(action); kind != NoAction {
		for index, item := range m.menu.items {
			if item.action == kind {
				return m.runMenuItem(index)
			}
		}
	}
	return Decision{Consumed: true}
}

func actionKind(action string) ActionKind {
	switch action {
	case keybind.NewSession:
		return NewSession
	case keybind.NewGroup:
		return NewGroup
	case keybind.NewConnection:
		return NewConnection
	case keybind.Fork:
		return Fork
	case keybind.Revive:
		return Revive
	case keybind.Restart:
		return Restart
	case keybind.Kill:
		return Kill
	case keybind.Archive:
		return Archive
	case keybind.Restore:
		return Restore
	case keybind.Delete:
		return Delete
	case keybind.Prompt:
		return Prompt
	case keybind.CopyReply:
		return CopyMenu
	case keybind.Terminal:
		return NewTerminal
	case keybind.Editor:
		return OpenEditor
	case keybind.Rename:
		return RenameAction
	case keybind.Move:
		return MoveToGroup
	case keybind.Review:
		return OpenReview
	case keybind.CancelEnd:
		return CancelEnd
	case keybind.ReorderUp:
		return MoveUp
	case keybind.ReorderDown:
		return MoveDown
	case keybind.MarkIdle:
		return MarkIdle
	default:
		return NoAction
	}
}
