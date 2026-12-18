package ui

import (
	"context"
	"errors"
	"log"

	"github.com/MattiaPun/MxTUI/internal/config"
	"github.com/MattiaPun/MxTUI/internal/matrix"
	tea "github.com/charmbracelet/bubbletea"
)

func (m model) handleSyncUpdate(msg matrix.UpdateMsg) (tea.Model, tea.Cmd) {
	if m.client == nil {
		return m, nil // Late update after logout
	}

	// Keep the cursor on the same room when the order changes
	var selected string
	if m.cursorRooms < len(m.rooms) {
		selected = m.rooms[m.cursorRooms].ID
	}
	m.rooms = msg.Rooms
	for i, r := range m.rooms {
		if r.ID == selected {
			m.cursorRooms = i
			break
		}
	}
	m.fixRoomsOffset()
	m.syncMode, m.syncErr = msg.Mode, msg.Err

	if m.openRoom != "" && msg.Changed[m.openRoom] {
		m.refreshTimeline()
	}

	return m, m.maybePaginate()
}

// refreshTimeline reloads the open room. When scrolled up and new messages
// arrive at the bottom, the scroll offset grows so the view stays put.
func (m *model) refreshTimeline() {
	oldLast := lastID(m.timeline)
	oldLines := len(timelineLines(m.timeline, m.timelineWidth()))

	m.timeline = m.client.Timeline(m.openRoom)

	if m.scroll > 0 && lastID(m.timeline) != oldLast {
		m.scroll += len(timelineLines(m.timeline, m.timelineWidth())) - oldLines
	}
}

func lastID(msgs []matrix.Message) string {
	if len(msgs) == 0 {
		return ""
	}
	return msgs[len(msgs)-1].ID
}

func (m model) handlePaginateResult(msg paginateResultMsg) (tea.Model, tea.Cmd) {
	m.paginating = false
	if msg.err != nil {
		log.Printf("[SYNC] Paginate %s failed: %v", msg.roomID, msg.err)
		m.status = "history: " + msg.err.Error()
		m.atStart[msg.roomID] = true // Stop retrying in a loop; reopening the room resets it
		return m, nil
	}
	if !msg.more {
		m.atStart[msg.roomID] = true
	}
	if msg.roomID == m.openRoom {
		m.timeline = m.client.Timeline(m.openRoom)
	}
	return m, m.maybePaginate()
}

// maybePaginate loads older history when the view reaches the top of the buffer.
func (m *model) maybePaginate() tea.Cmd {
	if m.client == nil || m.openRoom == "" || m.paginating || m.atStart[m.openRoom] || m.width == 0 {
		return nil
	}
	if room := m.openRoomData(); room != nil && room.Invite {
		return nil // No history before joining
	}
	lines := len(timelineLines(m.timeline, m.timelineWidth()))
	if m.scroll+m.timelineBodyHeight() < lines {
		return nil
	}
	m.paginating = true
	return paginateCmd(m.client, m.openRoom)
}

func (m model) handleLoginResult(msg loginResultMsg) (tea.Model, tea.Cmd) {
	m.loading = false
	m.browser = nil
	if msg.err != nil {
		if !errors.Is(msg.err, context.Canceled) {
			m.loginErr = msg.err.Error()
		}
		return m, nil
	}

	// A new device: crypto keys and sync state of an older login do not apply
	if err := matrix.WipeLocalState(); err != nil {
		m.loginErr = "could not wipe old local data: " + err.Error()
		return m, nil
	}
	config.AppCredentials.Account = msg.acc
	if err := config.SaveCredentials(); err != nil {
		m.loginErr = "could not save credentials: " + err.Error()
		return m, nil
	}

	if err := m.startClient(msg.acc); err != nil {
		m.loginErr = err.Error()
		return m, nil
	}
	m.loginErr = ""
	m.loginInputs[inputPassword].SetValue("")
	m.client.Start()
	return m, nil
}

func (m model) handleBrowserStarted(msg browserStartedMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.loading = false
		m.loginErr = msg.err.Error()
		return m, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.browser, m.browserCancel = msg.login, cancel
	return m, tea.Batch(openBrowser(msg.login.URL()), waitBrowserCmd(ctx, msg.login))
}

func (m model) handleLogoutResult(msg logoutResultMsg) (tea.Model, tea.Cmd) {
	m.loginErr = ""
	if msg.err != nil {
		// The token may already be dead; wipe local state anyway.
		log.Printf("[AUTH] Logout request failed: %v", msg.err)
		m.loginErr = "Logged out here, but the server did not confirm: " + msg.err.Error()
	}

	acc := config.Account{Homeserver: config.AppCredentials.Account.Homeserver, UserID: config.AppCredentials.Account.UserID}
	config.AppCredentials.Account = acc
	if err := config.SaveCredentials(); err != nil {
		m.loginErr = "could not wipe credentials: " + err.Error()
	}
	if err := matrix.WipeLocalState(); err != nil {
		m.loginErr = "could not wipe local data: " + err.Error()
	}

	m.client = nil
	m.rooms, m.timeline, m.openRoom = nil, nil, ""
	m.atStart = make(map[string]bool)
	m.cursorRooms, m.roomsOffset, m.scroll = 0, 0, 0
	m.confirmLogout = false
	m.e2ee = e2eeState{}
	m.viewMode = viewLogin
	return m, nil
}
