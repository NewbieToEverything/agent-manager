package rail

import (
	"time"

	"github.com/YoanWai/agent-manager/internal/ui/presentation"
	tea "github.com/charmbracelet/bubbletea"
)

const (
	MultiClickWindow = 400 * time.Millisecond
	autoscrollEvery  = 90 * time.Millisecond
)

func (m *Model) Hit(frame Frame, msg tea.MouseMsg, ctx MouseContext) (Selection, bool) {
	return frame.RowAt(msg.X, msg.Y-ctx.BodyOriginY, ctx.DividerX, ctx.FullWidth)
}

func (m *Model) Mouse(msg tea.MouseMsg, frame Frame, ctx MouseContext) Decision {
	if m.reorder.active {
		return m.reorderMouse(msg, frame, ctx)
	}
	if m.menu.active {
		return m.menuMouse(msg, frame, ctx)
	}
	if tea.MouseEvent(msg).IsWheel() {
		if step := presentation.WheelStep(msg); step != 0 {
			return m.Move(step, false)
		}
		return Decision{Consumed: true}
	}
	switch msg.Action {
	case tea.MouseActionPress:
		return m.mousePress(msg, frame, ctx)
	case tea.MouseActionMotion:
		selection, ok := m.Hit(frame, msg, ctx)
		if m.clickFocusKey != "" && (!ok || selection.key() != m.clickFocusKey) {
			m.clickFocusKey = ""
		}
		if m.pressKey != "" && !m.searching && msg.Button == tea.MouseButtonLeft && ok && selection.key() != m.pressKey {
			return m.liftPressedRow(msg, frame, ctx)
		}
		return Decision{Consumed: true}
	case tea.MouseActionRelease:
		return m.mouseRelease(msg, frame, ctx)
	default:
		return Decision{Consumed: true}
	}
}

func (m *Model) mousePress(msg tea.MouseMsg, frame Frame, ctx MouseContext) Decision {
	m.clickFocusKey, m.pressKey, m.doubleKey = "", "", ""
	if msg.Button == tea.MouseButtonRight {
		selection, ok := m.Hit(frame, msg, ctx)
		if !ok || m.searching {
			return Decision{Consumed: true}
		}
		return m.openMenu(selection, msg.X, msg.Y, false)
	}
	if msg.Button != tea.MouseButtonLeft {
		return Decision{Consumed: true}
	}
	selection, ok := m.Hit(frame, msg, ctx)
	if !ok {
		return Decision{Consumed: true}
	}
	index := m.rowIndex(selection.key())
	if index < 0 {
		return Decision{Consumed: true}
	}
	previous := m.cursor
	if m.searching || !frame.InWindow(selection) {
		m.listClickAt = time.Time{}
		m.cursor = index
		return previewSelectionDecision(previous != index, selection)
	}
	now := ctx.Now
	if now.IsZero() {
		now = time.Now()
	}
	key := selection.key()
	double := !m.listClickAt.IsZero() && m.listClickKey == key && now.Sub(m.listClickAt) < MultiClickWindow
	m.listClickAt, m.listClickKey = now, key
	localY := msg.Y - ctx.BodyOriginY
	if m.onHandle(msg.X, localY, selection, frame) {
		m.cursor = index
		m.listClickAt = time.Time{}
		m.enterReorder(key)
		return previewSelectionDecision(previous != index, selection)
	}
	if m.onMenuButton(msg.X, localY, selection, frame) {
		m.listClickAt = time.Time{}
		return m.openMenu(selection, msg.X, msg.Y, true)
	}
	m.cursor = index
	row := m.rows[index]
	decision := previewSelectionDecision(previous != index, selection)
	// Only a row that paints a handle can be dragged, so a press on the
	// rest of it lifts the same rows the handle does.
	if _, draggable := frame.Handles[key]; draggable {
		m.pressKey = key
	}
	// A remote row's focus is an SSH attach that takes the terminal, which
	// a single click should not start.
	if !ctx.FullLayout && row.kind == SessionRow && row.host == "" {
		if !row.sess.Archived {
			m.clickFocusKey = key
		}
		return decision
	}
	if !double {
		return decision
	}
	m.listClickAt = time.Time{}
	if m.pressKey != "" {
		// The second press may start a drag, so the double click waits for
		// the release.
		m.doubleKey = key
		return decision
	}
	return m.doubleClick(row, selection, decision)
}

func (m *Model) doubleClick(row treeRow, selection Selection, decision Decision) Decision {
	if row.folds() {
		collapse := m.toggleCollapse()
		collapse.SelectionChanged = decision.SelectionChanged
		collapse.SelectionEffect = decision.SelectionEffect
		collapse.Selection = selection
		return collapse
	}
	if row.sess.Archived {
		return decision
	}
	decision.Intent = Intent{Kind: Focus, Target: selection}
	return decision
}

func (m *Model) mouseRelease(msg tea.MouseMsg, frame Frame, ctx MouseContext) Decision {
	key, double := m.clickFocusKey, m.doubleKey
	m.clickFocusKey, m.pressKey, m.doubleKey = "", "", ""
	if double != "" {
		key = double
	}
	if key == "" || m.searching {
		return Decision{Consumed: true}
	}
	selection, ok := m.Hit(frame, msg, ctx)
	if !ok || selection.key() != key {
		return Decision{Consumed: true}
	}
	index := m.rowIndex(key)
	if index < 0 {
		return Decision{Consumed: true}
	}
	previous := m.cursor
	m.cursor = index
	decision := previewSelectionDecision(previous != index, selection)
	if double != "" {
		return m.doubleClick(m.rows[index], selection, decision)
	}
	decision.Intent = Intent{Kind: Focus, Target: selection}
	return decision
}

// ForgetPress drops a press whose release went to another surface, so a
// later press the rail never sees cannot drag or click the old row.
func (m *Model) ForgetPress() {
	m.pressKey, m.clickFocusKey, m.doubleKey = "", "", ""
}

// liftPressedRow starts a drag of the row a press landed on once the
// pointer reaches another row, so a click that wobbles inside its own row
// still selects and focuses.
func (m *Model) liftPressedRow(msg tea.MouseMsg, frame Frame, ctx MouseContext) Decision {
	key := m.pressKey
	m.pressKey, m.clickFocusKey, m.doubleKey, m.listClickAt = "", "", "", time.Time{}
	index := m.rowIndex(key)
	if index < 0 {
		return Decision{Consumed: true}
	}
	// The wheel may have moved the cursor while the button was held, so the
	// preview follows the row coming back under it.
	previous, selection := m.cursor, m.rows[index].selection()
	m.cursor = index
	m.enterReorder(key)
	m.reorder.fromBody = true
	decision := m.reorderMouse(msg, frame, ctx)
	if previous != index {
		decision.SelectionChanged = true
		decision.SelectionEffect = SelectionEffectPreview
		decision.Selection = selection
	}
	return decision
}

func previewSelectionDecision(changed bool, selection Selection) Decision {
	decision := Decision{Consumed: true, SelectionChanged: changed, Selection: selection}
	if changed {
		decision.SelectionEffect = SelectionEffectPreview
	}
	return decision
}

func (m Model) onRowHead(localY int, selection Selection, frame Frame) bool {
	if !frame.InWindow(selection) || localY < 0 || localY >= len(frame.Lines) {
		return false
	}
	if localY == 0 {
		return true
	}
	previous := frame.Lines[localY-1]
	return !previous.HitOK || previous.Hit != selection
}

func (m Model) onHandle(x, localY int, selection Selection, frame Frame) bool {
	handle, ok := frame.Handles[selection.key()]
	return ok && x >= handle-1 && x <= handle+1 && m.onRowHead(localY, selection, frame)
}

func (m Model) onMenuButton(x, localY int, selection Selection, frame Frame) bool {
	return x >= frame.Width-menuButtonWidth && x <= frame.Width && m.onRowHead(localY, selection, frame)
}

func (m *Model) menuMouse(msg tea.MouseMsg, frame Frame, ctx MouseContext) Decision {
	if tea.MouseEvent(msg).IsWheel() {
		if step := presentation.WheelStep(msg); step != 0 {
			m.menu.index = m.menu.nextItem(m.menu.index, step)
		}
		return Decision{Consumed: true}
	}
	index, onItem := m.menuItemAt(msg.X, msg.Y, frame)
	switch msg.Action {
	case tea.MouseActionMotion:
		if onItem {
			m.menu.index = index
		}
		return Decision{Consumed: true}
	case tea.MouseActionRelease:
		held, pressed := m.menu.held, m.menu.pressed
		m.menu.held, m.menu.pressed = false, -1
		if onItem && (held || index == pressed) {
			return m.runMenuItem(index)
		}
		return Decision{Consumed: true}
	}
	if onItem {
		// The entry runs on the release, so an attach or an editor it
		// starts never receives the button coming back up.
		if msg.Button == tea.MouseButtonLeft {
			m.menu.index, m.menu.pressed = index, index
		}
		return Decision{Consumed: true}
	}
	m.menu = rowMenu{}
	if msg.Button == tea.MouseButtonRight {
		if selection, ok := m.Hit(frame, msg, ctx); ok {
			return m.openMenu(selection, msg.X, msg.Y, false)
		}
	}
	return Decision{Consumed: true}
}

func (m Model) menuItemAt(x, y int, frame Frame) (int, bool) {
	menu := frame.MenuRect
	if x <= menu.Left || x >= menu.Left+menu.Width-1 {
		return 0, false
	}
	row := y - menu.Top - 1
	index := row + frame.MenuFirst
	return index, row >= 0 && row < menu.Height-2 && index < len(m.menu.items) && m.menu.items[index].label != ""
}

func (m *Model) reorderMouse(msg tea.MouseMsg, frame Frame, ctx MouseContext) Decision {
	if m.reorder.cancelling {
		return Decision{Consumed: true}
	}
	if tea.MouseEvent(msg).IsWheel() {
		if step := presentation.WheelStep(msg); step != 0 {
			return m.stepLifted(step)
		}
		return Decision{Consumed: true}
	}
	switch msg.Action {
	case tea.MouseActionMotion:
		if !m.reorder.dragging {
			return Decision{Consumed: true}
		}
		decision := Decision{Consumed: true}
		if selection, ok := m.Hit(frame, msg, ctx); ok {
			if drop, resolved := m.resolveDrop(selection); resolved {
				m.reorder.drop = &drop
			} else {
				m.reorder.drop = nil
				decision.Mutations = m.planDrag(selection)
			}
		}
		decision.AutoScroll = m.trackDragEdge(msg, frame, ctx)
		return decision
	case tea.MouseActionRelease:
		if !m.reorder.dragging {
			return Decision{Consumed: true}
		}
		m.reorder.dragging = false
		switch {
		case m.reorder.drop != nil:
			request, ok := m.dropMutation(*m.reorder.drop)
			if !ok {
				m.finishReorder()
				return Decision{Consumed: true}
			}
			return Decision{Consumed: true, Mutations: []Mutation{request}}
		case m.reorder.moved || m.reorder.fromBody:
			m.finishReorder()
		default:
			m.reorder.autoscroll.anchored = false
		}
		return Decision{Consumed: true}
	case tea.MouseActionPress:
		selection, onRail := m.Hit(frame, msg, ctx)
		if onRail && msg.Button == tea.MouseButtonLeft && selection.key() == m.reorder.key &&
			m.onHandle(msg.X, msg.Y-ctx.BodyOriginY, selection, frame) {
			if m.reorder.drop != nil {
				// The last drop is still saving; its reply must not end this drag.
				m.enterReorder(m.reorder.key)
				return Decision{Consumed: true}
			}
			m.reorder.dragging = true
			return Decision{Consumed: true}
		}
		m.finishReorder()
		return m.Mouse(msg, frame, ctx)
	default:
		return Decision{Consumed: true}
	}
}

func (m *Model) trackDragEdge(msg tea.MouseMsg, frame Frame, ctx MouseContext) *AutoScrollRequest {
	scroll := &m.reorder.autoscroll
	scroll.x, scroll.y = msg.X, msg.Y
	scroll.edge = m.dragEdge(msg.Y-ctx.BodyOriginY, frame)
	if scroll.edge == 0 || scroll.running {
		return nil
	}
	scroll.running = true
	return &AutoScrollRequest{Lift: m.reorder.lift, After: autoscrollEvery}
}

func (m Model) dragEdge(localY int, frame Frame) int {
	first, last := -1, -1
	for index, line := range frame.Lines {
		if line.HitOK {
			if first < 0 {
				first = index
			}
			last = index
		}
	}
	switch {
	case first >= 0 && localY <= first && frame.Window.Start > 0:
		return -1
	case last >= 0 && localY >= last && frame.Window.End < len(m.rows):
		return 1
	default:
		return 0
	}
}

func (m *Model) ApplyAutoScroll(tick AutoScrollTick, frame Frame, ctx MouseContext) Decision {
	if tick.Lift != m.reorder.lift {
		return Decision{Consumed: true}
	}
	scroll := &m.reorder.autoscroll
	if !m.reorder.dragging || scroll.edge == 0 {
		scroll.running = false
		return Decision{Consumed: true}
	}
	decision := Decision{Consumed: true}
	msg := tea.MouseMsg{X: scroll.x, Y: scroll.y}
	if selection, ok := m.Hit(frame, msg, ctx); ok {
		if drop, resolved := m.resolveDrop(selection); resolved {
			m.reorder.drop = &drop
		} else {
			m.reorder.drop = nil
			decision.Mutations = m.planDrag(selection)
		}
	}
	next := frame.Window.Start - 1
	if scroll.edge > 0 {
		next = frame.Window.End
	}
	if next < 0 || next >= len(m.rows) {
		scroll.running = false
		return decision
	}
	scroll.anchor, scroll.anchored = next, true
	scroll.edge = m.dragEdge(scroll.y-ctx.BodyOriginY, frame)
	decision.AutoScroll = &AutoScrollRequest{Lift: tick.Lift, After: autoscrollEvery}
	return decision
}
