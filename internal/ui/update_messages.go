package ui

import (
	"context"
	"errors"
	"log"

	tea "charm.land/bubbletea/v2"
	"git.punjwani.pm/Mattia/MxTUI/internal/config"
	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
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

	for room := range msg.Gaps {
		delete(m.atStart, room)
	}
	if m.openRoom != "" && msg.Changed[m.openRoom] {
		m.followNew()
		m.refreshTimeline()
	}
	if m.openRoom != "" && m.openRoomData() == nil {
		// Left or forgotten elsewhere (or with /leave): close it
		m.closeThread()
		m.changePlace(func() { m.openRoom, m.timeline = "", nil })
		m.confirmDelete, m.reacting = "", false
		if m.focus != focusRooms && m.focus != focusRail {
			m.composer.Blur()
			m.focus = focusRooms
		}
	}

	var reload tea.Cmd
	if m.threadRoot != "" && msg.Gaps[m.openRoom] {
		reload = loadThreadCmd(m.client, m.openRoom, m.threadRoot)
	}
	return m, tea.Batch(m.maybePaginate(), m.markRead(), m.openWhenSynced(), m.noticeCmd(msg.Notices), reload)
}

// markRead moves the read marker to the newest message of the open room.
func (m *model) markRead() tea.Cmd {
	if m.client == nil || m.openRoom == "" || m.blurred {
		return nil // Nobody looks at the room while another window has the focus
	}
	newest := m.client.NewestEvent(m.openRoom)
	if newest == "" || m.readSent[m.openRoom] == newest {
		return nil
	}
	m.readSent[m.openRoom] = newest
	return markReadCmd(m.client, m.openRoom, newest)
}

func (m model) handleActionResult(msg actionResultMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		log.Printf("[UI] Action failed: %v", msg.err)
		if msg.unread != "" { // The next update from sync tries again
			if m.readSent[msg.unread] == msg.unreadID {
				delete(m.readSent, msg.unread)
			}
			return m, nil
		}
		m.status = msg.err.Error()
		if msg.unsent != nil && m.client != nil {
			m.status = "send failed: " + m.status
			m.returnDraft(msg.to, *msg.unsent)
		}
	} else if msg.status != "" {
		m.status = msg.status
	}
	return m, nil
}

func (m model) handlePaginateResult(msg paginateResultMsg) (tea.Model, tea.Cmd) {
	m.paginating = false
	if msg.err != nil {
		log.Printf("[SYNC] Paginate %s failed: %v", msg.roomID, msg.err)
		if msg.roomID == m.openRoom {
			m.status = "history: " + msg.err.Error()
			if !m.jump.lookup {
				m.jump = jumpState{}
			}
		}
	}
	if msg.err != nil || !msg.more {
		m.atStart[msg.roomID] = true // After an error, reopening the room resets it
	}
	if msg.roomID == m.openRoom && m.client != nil {
		m.refreshTimeline()
	}
	if m.jump.event != "" && !m.jump.lookup {
		return m, m.continueJump()
	}
	return m, m.maybePaginate()
}

// maybePaginate loads older history when the view reaches the top of the buffer.
func (m *model) maybePaginate() tea.Cmd {
	if m.client == nil || m.openRoom == "" || m.inThread || m.paginating || m.atStart[m.openRoom] || m.width == 0 {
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
	if msg.login != nil && msg.login != m.browser {
		return m, nil // Cancelled, and maybe another one runs
	}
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
	if err := config.SetAccount(msg.acc); err != nil {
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
	loginErr := ""
	if msg.err != nil {
		// The token may already be dead; wipe local state anyway.
		log.Printf("[AUTH] Logout request failed: %v", msg.err)
		loginErr = "Logged out here, but the server did not confirm: " + msg.err.Error()
	}

	acc := config.CurrentAccount()
	if err := config.SetAccount(config.Account{Homeserver: acc.Homeserver, UserID: acc.UserID}); err != nil {
		loginErr = "could not wipe credentials: " + err.Error()
	}
	if err := matrix.WipeLocalState(); err != nil {
		loginErr = "could not wipe local data: " + err.Error()
	}

	// Nothing of this login may reach the next one
	fresh := InitialModel(m.send)
	fresh.loginErr, fresh.quiet, fresh.blurred = loginErr, m.quiet, m.blurred
	fresh.art.cell, fresh.art.px = m.art.cell, m.art.px // The terminal tells it only once
	return fresh.Update(tea.WindowSizeMsg{Width: m.width, Height: m.height})
}
