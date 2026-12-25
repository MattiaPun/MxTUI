package ui

import (
	"context"

	tea "charm.land/bubbletea/v2"
	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
)

// Pages of history to load at most while looking for a message.
const jumpPages = 40

// jumpState is a message to select once enough history is loaded.
type jumpState struct {
	room  string
	event string
	pages int

	lookup bool // The server is asked for the message first, see jumpToEvent
}

// jumpMsg is the message that jumpToEvent asked for.
type jumpMsg struct {
	room, event string
	msg         matrix.Message
	err         error
}

const jumpStatus = "looking for the message..."

// jumpToEvent selects a message of which only the ID is known. Outside the
// pane it is looked up first: it may be in a thread.
func (m *model) jumpToEvent(roomID, eventID string) tea.Cmd {
	if roomID == m.openRoom {
		if i := indexOf(m.timeline, eventID); i >= 0 {
			m.focus = focusTimeline
			m.setCursor(i)
			m.scrollToCursor()
			return m.maybePaginate()
		}
	}
	m.jump = jumpState{room: roomID, event: eventID, lookup: true}
	m.status = jumpStatus
	client := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		msg, err := client.FetchMessage(ctx, roomID, eventID)
		return jumpMsg{room: roomID, event: eventID, msg: msg, err: err}
	}
}

func (m *model) handleJump(msg jumpMsg) tea.Cmd {
	if j := m.jump; !j.lookup || j.room != msg.room || j.event != msg.event {
		return nil // The user went on with something else
	}
	m.stopJump()
	if msg.err != nil {
		m.status = "could not load the message: " + msg.err.Error()
		return nil
	}
	return m.jumpTo(msg.room, msg.msg)
}

// jumpTo opens a room and selects a message in it, or opens its thread.
func (m *model) jumpTo(roomID string, msg matrix.Message) tea.Cmd {
	room := m.roomByID(roomID)
	if room == nil || room.Invite {
		m.status = "this room is no longer in your list"
		return nil
	}
	m.jump = jumpState{}
	show := m.goToRoom(*room)
	if msg.ThreadRoot != "" {
		load := m.openThread(msg.ThreadRoot)
		m.cursorMsg = msg.ID // Selected once the thread is there
		return tea.Batch(show, load)
	}
	m.jump = jumpState{room: roomID, event: msg.ID}
	m.status = jumpStatus
	return tea.Batch(show, m.continueJump())
}

// goToRoom opens a room and selects it in the room list, in Home when the
// selected space does not have it.
func (m *model) goToRoom(room matrix.Room) tea.Cmd {
	if m.selectRoom(room.ID); m.roomQuery() == "" && !m.inSpace(room) {
		m.selectSpace("")
		m.selectRoom(room.ID)
	}
	m.fixRoomsOffset()
	return m.showRoom(room)
}

// moved reports whether a room was upgraded: nobody can write in it any more.
func moved(room *matrix.Room) bool { return room != nil && room.Replacement != "" }

// followUpgrade goes to the room that replaced this one.
func (m *model) followUpgrade(room matrix.Room) tea.Cmd {
	next := m.roomByID(room.Replacement)
	switch {
	case next == nil:
		m.rs.askJoin(room.Replacement, []string{room.ReplacementVia})
	case next.Invite:
		m.rs.open(ropInvite, next.ID)
	default:
		return m.goToRoom(*next)
	}
	return nil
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
