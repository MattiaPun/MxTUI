package ui

import (
	tea "github.com/charmbracelet/bubbletea"
)

const wheelLines = 3

// handleMouse: the wheel scrolls what is under the pointer. A click selects a
// message or a space, or opens a room. A second click on a message opens its
// thread. Popups and the full-screen views only take keys.
func (m model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	wheel := 0
	switch {
	case msg.Button == tea.MouseButtonWheelUp:
		wheel = -1
	case msg.Button == tea.MouseButtonWheelDown:
		wheel = 1
	case msg.Button != tea.MouseButtonLeft || msg.Action != tea.MouseActionPress:
		return m, nil
	}
	if m.viewMode != viewMain || m.width < minWidth || m.height < minHeight || m.popupShown() {
		return m, nil
	}

	l := m.layout()
	x, y := msg.X, msg.Y-1 // Line inside the borders
	if y < 0 || y >= l.listH {
		return m, nil
	}
	if l.rail {
		if x < railWidth+2 {
			return m.mouseRail(y, wheel)
		}
		x -= railWidth + 2
	}
	if x < l.listW+2 {
		return m.mouseRooms(y, wheel)
	}
	if m.openRoom == "" {
		return m, nil
	}

	inThread := m.inThread
	if l.threadW > 0 {
		inThread = x-l.listW-2 >= l.mainW+2
	}
	if y >= l.timelineH && (!inThread || l.threadW == 0) {
		if wheel == 0 && y >= l.timelineH+2 {
			return m, m.focusComposer()
		}
		return m, nil
	}
	if wheel != 0 {
		// Scrolls the pane under the pointer without making it active
		swap := inThread != m.inThread
		if swap {
			m.swapPane()
		}
		lines, _ := m.timelineRows()
		m.scroll -= wheel * wheelLines
		m.clampScroll(len(lines))
		m.cursorToView()
		if swap {
			m.swapPane()
		}
		return m, m.maybePaginate()
	}

	m.setPane(inThread)
	if m.focus == focusComposer {
		m.leaveComposer()
	}
	m.focus = focusTimeline
	_, owner := m.timelineRows()
	start, end := m.visibleRange(len(owner))
	line := end - (m.timelineBodyHeight() - (y - 2)) // Under the header; the text sticks to the bottom
	if y < 2 || line < start || line >= end || owner[line] < 0 {
		return m, nil
	}
	again := owner[line] == m.cursorIndex()
	m.setCursor(owner[line])
	if again && hasThread(&m.timeline[owner[line]]) && !m.inThread {
		return m, m.openThread(threadOf(&m.timeline[owner[line]]))
	}
	return m, nil
}

func (m model) mouseRail(y, wheel int) (tea.Model, tea.Cmd) {
	if wheel != 0 {
		m.moveSpace(wheel)
		return m, nil
	}
	spaces := m.spaces()
	at := 0
	for i, s := range spaces {
		if s.ID == m.rs.space {
			at = i + 1
		}
	}
	first := max(at-max(m.layout().listH/2, 1)+1, 0) // As railContent scrolls
	if i := first + y/2; i == 0 {
		m.selectSpace("")
	} else if i <= len(spaces) {
		m.selectSpace(spaces[i-1].ID)
	}
	return m, nil
}

func (m model) mouseRooms(y, wheel int) (tea.Model, tea.Cmd) {
	if m.search.mode != searchRooms {
		if wheel != 0 {
			m.search.idx = clamp(m.search.idx+wheel, 0, m.search.count()-1)
		}
		return m, nil
	}
	if wheel != 0 {
		m.cursorRooms += wheel
		m.fixRoomsOffset()
		if m.client != nil && m.cursorRooms >= len(m.roomList())-m.roomListHeight()/2 {
			m.client.LoadMoreRooms()
		}
		return m, nil
	}
	rows := roomRows(m.roomList())
	i := m.roomsOffset + y - 3 // Name, summary and a blank line on top
	if y < 3 || i >= len(rows) || rows[i] < 0 {
		return m, nil
	}
	m.filtering = false
	m.filter.Blur()
	if m.focus == focusComposer {
		m.leaveComposer()
	}
	m.focus = focusRooms
	m.cursorRooms = rows[i]
	return m.openSelectedRoom()
}

// popupShown reports whether something covers the panes.
func (m model) popupShown() bool {
	return m.e2eeShown() || m.confirmLogout || m.confirmDelete != "" || m.reacting ||
		m.rs.popup != ropNone || m.showHelp || m.rs.info != nil
}
