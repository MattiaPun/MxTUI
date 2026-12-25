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
	if rooms := m.roomList(); m.cursorRooms < len(rooms) {
		selected = rooms[m.cursorRooms].ID
	}
	m.rooms = msg.Rooms
	m.checkSpace()
	m.selectRoom(selected)
	m.fixRoomsOffset()
	m.syncMode, m.syncErr = msg.Mode, msg.Err

	if m.openRoom != "" && msg.Changed[m.openRoom] {
		m.refreshTimeline()
	}
	if m.openRoom != "" && m.openRoomData() == nil {
		// Left or forgotten elsewhere (or with /leave): close it
		m.openRoom, m.timeline, m.replyTo, m.editing = "", nil, "", ""
		if m.focus != focusRooms && m.focus != focusRail {
			m.composer.Blur()
			m.focus = focusRooms
		}
	}

	return m, tea.Batch(m.maybePaginate(), m.markRead(), m.openWhenSynced())
}

// markRead moves the read marker to the newest message of the open room.
func (m *model) markRead() tea.Cmd {
	if m.client == nil || m.openRoom == "" {
		return nil
	}
	for i := len(m.timeline) - 1; i >= 0; i-- {
		msg := m.timeline[i]
		if msg.Pending {
			continue
		}
		if m.readSent[m.openRoom] == msg.ID {
			return nil
		}
		m.readSent[m.openRoom] = msg.ID
		return markReadCmd(m.client, m.openRoom, msg.ID)
	}
	return nil
}

func (m model) handleActionResult(msg actionResultMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		log.Printf("[UI] Action failed: %v", msg.err)
		m.status = msg.err.Error()
		if msg.unsent != "" && msg.room == m.openRoom && m.composer.Value() == "" {
			m.composer.SetValue(msg.unsent)
			m.composer.SetHeight(m.composerRows())
		}
	} else if msg.status != "" {
		m.status = msg.status
	}
	return m, nil
}

// refreshTimeline reloads the open room. When scrolled up and new messages
// arrive at the bottom, the scroll offset grows so the view stays put.
func (m *model) refreshTimeline() {
	oldLast := lastID(m.timeline)
	oldLines, _ := m.timelineRows()

	m.timeline = m.client.Timeline(m.openRoom)

	if m.scroll > 0 && lastID(m.timeline) != oldLast {
		newLines, _ := m.timelineRows()
		m.scroll += len(newLines) - len(oldLines)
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
	lines, _ := m.timelineRows()
	if m.scroll+m.timelineBodyHeight() < len(lines) {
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
	m.cursorMsg, m.anchor, m.replyTo, m.editing = "", "", "", ""
	m.readSent = make(map[string]string)
	m.composer.Reset()
	m.atStart = make(map[string]bool)
	m.cursorRooms, m.roomsOffset, m.scroll = 0, 0, 0
	m.confirmLogout = false
	m.e2ee = e2eeState{}
	m.rs = roomState{}
	m.viewMode = viewLogin
	return m, nil
}
