package ui

import (
	"github.com/MattiaPun/MxTUI/internal/matrix"
	tea "github.com/charmbracelet/bubbletea"
)

// Pages of history to load at most while looking for a message.
const jumpPages = 40

// jumpState is a message to select once enough history is loaded.
type jumpState struct {
	room  string
	event string
	pages int
}

const jumpStatus = "looking for the message..."

// jumpTo opens a room and selects a message in it, or opens its thread.
func (m *model) jumpTo(roomID string, msg matrix.Message) tea.Cmd {
	room := m.roomByID(roomID)
	if room == nil || room.Invite {
		m.status = "this room is no longer in your list"
		return nil
	}
	if m.selectRoom(roomID); m.roomQuery() == "" && !m.inSpace(*room) {
		m.selectSpace("")
		m.selectRoom(roomID)
	}
	m.fixRoomsOffset()
	m.jump = jumpState{}
	show := m.showRoom(*room)
	if msg.ThreadRoot != "" {
		load := m.openThread(msg.ThreadRoot)
		m.cursorMsg = msg.ID // Selected once the thread is there
		return tea.Batch(show, load)
	}
	m.jump = jumpState{room: roomID, event: msg.ID}
	m.status = jumpStatus
	return tea.Batch(show, m.continueJump())
}

// continueJump selects the message, or loads the next page of history.
func (m *model) continueJump() tea.Cmd {
	if m.openRoom != m.jump.room {
		m.stopJump() // Another room opened, or this one closed
		return m.maybePaginate()
	}
	if i := indexOf(m.timeline, m.jump.event); i >= 0 {
		m.stopJump()
		m.setCursor(i)
		m.scrollToCursor()
		return m.maybePaginate()
	}
	if m.atStart[m.openRoom] || m.jump.pages >= jumpPages {
		m.stopJump()
		m.status = "the message is not in the history that could be loaded"
		return nil
	}
	if m.paginating {
		return nil // Its result comes back here
	}
	m.jump.pages++
	m.paginating = true
	return paginateCmd(m.client, m.openRoom)
}

func (m *model) stopJump() {
	if m.jump.event != "" && m.status == jumpStatus {
		m.status = ""
	}
	m.jump = jumpState{}
}
