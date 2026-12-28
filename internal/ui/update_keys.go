package ui

import (
	"slices"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/MattiaPun/MxTUI/internal/config"
	"github.com/MattiaPun/MxTUI/internal/matrix"
)

// keyOf names a pressed key. It is empty for other messages: a paste runs
// through the key handlers too, matches no binding and ends in the input.
func keyOf(msg tea.Msg) string {
	if k, ok := msg.(tea.KeyPressMsg); ok {
		return k.String()
	}
	return ""
}

func keyMatches(key string, bindings []string) bool {
	for _, k := range bindings {
		if k == key {
			return true
		}
	}
	return false
}

// isPrefix reports whether key starts a multi-key binding such as "gg".
func isPrefix(key string, bindings []string) bool {
	for _, k := range bindings {
		if len(k) > len(key) && strings.HasPrefix(k, key) {
			return true
		}
	}
	return false
}

func clamp(v, lo, hi int) int {
	if hi < lo {
		return lo
	}
	return max(lo, min(v, hi))
}

func (m model) handleKeys(msg tea.Msg) (tea.Model, tea.Cmd) {
	key := keyOf(msg)
	kb := config.AppConfig.Keybinds
	if key != "" && m.focus != focusComposer {
		m.status = "" // Seen: the next key clears it
	}

	if keyMatches(key, kb.Global.HardQuit) {
		return m, tea.Quit
	}

	if m.viewMode == viewLogin {
		return m.loginKeys(msg)
	}

	m.stopJump() // The user goes on with something else

	if m.e2ee.active() {
		return m.e2eeKeys(msg)
	}
	// In the composer, a key bound to both pastes
	pasting := m.focus == focusComposer && keyMatches(key, kb.Messages.PasteImage)
	if keyMatches(key, kb.Other.VerifySession) && !pasting {
		return m, m.e2ee.openWaiting()
	}

	if m.confirmLogout {
		switch key {
		case "y", "enter":
			m.confirmLogout, m.loading = false, true
			m.status = "logging out..."
			return m, logoutCmd(m.client)
		case "n", "esc", "q":
			m.confirmLogout = false
		}
		return m, nil
	}

	if m.confirmDelete != "" {
		return m.confirmDeleteKeys(key)
	}
	if m.reacting {
		return m.reactKeys(msg)
	}
	if m.rs.popup != ropNone {
		return m.roomPopupKeys(msg)
	}
	if keyMatches(key, kb.Search.FocusSearch) && !m.filtering && m.focus != focusComposer {
		m.rs.info, m.showHelp, m.lastKey = nil, false, ""
		m.focus, m.filtering = focusRooms, true
		return m, m.filter.Focus()
	}
	if m.rs.info != nil {
		return m.infoKeys(key)
	}
	if m.filtering {
		return m.filterKeys(msg)
	}
	if m.focus == focusComposer {
		return m.composerKeys(msg)
	}

	if key == "" {
		return m, nil // Pasted with no input focused
	}

	if keyMatches(key, kb.Global.Help) {
		m.showHelp, m.helpScroll = !m.showHelp, 0
		return m, nil
	}
	if m.showHelp {
		if keyMatches(key, kb.Global.Back) || keyMatches(key, kb.Global.Quit) {
			m.showHelp = false
		}
		m.scrollHelp(key)
		return m, nil
	}

	if keyMatches(key, kb.Global.Quit) {
		return m, tea.Quit
	}

	if keyMatches(key, kb.Other.Logout) {
		m.confirmLogout = !m.loading // Not twice
		return m, nil
	}

	if keyMatches(key, kb.Global.CycleFocusNext) {
		return m, m.cycleFocus(1)
	}
	if keyMatches(key, kb.Global.CycleFocusPrev) {
		return m, m.cycleFocus(-1)
	}

	// Multi-key bindings such as "gg"
	combo := m.lastKey + key
	m.lastKey = ""
	if keyMatches(combo, kb.Navigation.Top) {
		key = combo
	} else if isPrefix(combo, kb.Navigation.Top) || isPrefix(combo, kb.Navigation.Bottom) {
		m.lastKey = combo
		return m, nil
	}

	if next, cmd, ok := m.globalKeys(key); ok {
		return next, cmd
	}

	if next, cmd, ok := m.roomActionKeys(key); ok {
		return next, cmd
	}

	switch m.focus {
	case focusRail:
		return m.railKeys(key)
	case focusRooms:
		return m.roomKeys(key)
	case focusTimeline:
		return m.timelineKeys(key)
	}
	return m, nil
}

func (m model) roomKeys(key string) (tea.Model, tea.Cmd) {
	kb := config.AppConfig.Keybinds
	nav := kb.Navigation
	page := m.roomListHeight()
	rooms := m.roomList()

	switch {
	case keyMatches(key, kb.Global.Back) && m.filter.Value() != "":
		var selected string
		if m.cursorRooms < len(rooms) {
			selected = rooms[m.cursorRooms].ID
		}
		m.closeSearch()
		m.cursorRooms = 0
		m.selectRoom(selected)
	case keyMatches(key, kb.Messages.Compose):
		return m, m.focusComposer()
	case keyMatches(key, nav.Up):
		m.cursorRooms--
	case keyMatches(key, nav.Down):
		m.cursorRooms++
	case keyMatches(key, nav.Top):
		m.cursorRooms = 0
	case keyMatches(key, nav.Bottom):
		m.cursorRooms = len(rooms) - 1
	case keyMatches(key, nav.GoPageUp):
		m.cursorRooms -= page
	case keyMatches(key, nav.GoPageDown):
		m.cursorRooms += page
	case keyMatches(key, nav.GoHalfPageUp):
		m.cursorRooms -= page / 2
	case keyMatches(key, nav.GoHalfPageDown):
		m.cursorRooms += page / 2
	case keyMatches(key, nav.Select):
		return m.openSelectedRoom()
	default:
		return m, nil
	}

	m.fixRoomsOffset()
	if m.cursorRooms >= len(rooms)-page/2 && m.client != nil {
		m.client.LoadMoreRooms()
	}
	return m, nil
}

// fixRoomsOffset clamps the cursor and scrolls the room list to keep it visible.
func (m *model) fixRoomsOffset() {
	rooms := m.roomList()
	m.cursorRooms = clamp(m.cursorRooms, 0, len(rooms)-1)
	height := m.roomListHeight()
	rows := roomRows(rooms)
	pos := max(slices.Index(rows, m.cursorRooms), 0)
	top := pos
	if pos > 0 && rows[pos-1] < 0 {
		top-- // Show the section header with its first room
	}
	if top < m.roomsOffset {
		m.roomsOffset = top
	} else if pos >= m.roomsOffset+height {
		m.roomsOffset = pos - height + 1
	}
	m.roomsOffset = clamp(m.roomsOffset, 0, len(rows)-height)
}

func (m model) openSelectedRoom() (tea.Model, tea.Cmd) {
	rooms := m.roomList()
	if m.cursorRooms >= len(rooms) {
		return m, nil
	}
	room := rooms[m.cursorRooms]
	if room.Invite {
		m.rs.open(ropInvite, room.ID)
		return m, nil
	}
	return m, m.showRoom(room)
}

// showRoom opens a joined room in the timeline.
func (m *model) showRoom(room matrix.Room) tea.Cmd {
	m.rs.openNext = ""
	stop := m.stopTyping()
	m.closeThread()
	if room.ID != m.openRoom {
		clear(m.revealed)
		m.cursorMsg, m.anchor = "", ""
		m.changePlace(func() { m.openRoom = room.ID })
		m.readAt = m.client.ReadAt(room.ID) // Before markRead moves it
	}
	m.scroll = 0
	m.status = ""
	delete(m.atStart, room.ID) // Retry history that failed before
	m.art.retry()
	m.timeline = m.client.Timeline(room.ID)
	m.client.OpenRoom(room.ID)
	m.composer.Blur()
	m.focus = focusTimeline
	var unmark tea.Cmd
	if room.Marked { // Maybe with nothing new to read, which markRead leaves alone
		unmark = unreadCmd(m.client, room.ID, false, "")
	}
	return tea.Batch(stop, unmark, m.maybePaginate(), m.markRead(), roomTrustCmd(m.client, room.ID))
}

// closeRoom leaves no room open, so that new messages stay unread.
func (m *model) closeRoom() tea.Cmd {
	stop := m.stopTyping()
	m.closeThread()
	m.changePlace(func() { m.openRoom = "" })
	m.timeline, m.cursorMsg, m.anchor, m.scroll, m.readAt = nil, "", "", 0, 0
	m.focus = focusRooms
	return stop
}

func (m model) timelineKeys(key string) (tea.Model, tea.Cmd) {
	kb := config.AppConfig.Keybinds
	nav := kb.Navigation
	page := m.timelineBodyHeight()
	lines, _ := m.timelineRows()
	total := len(lines)

	if next, cmd, ok := m.messageKeys(key); ok {
		return next, cmd
	}

	switch {
	case keyMatches(key, kb.Global.Back):
		if m.anchor != "" {
			m.anchor = ""
			return m, nil
		}
		if m.inThread {
			m.closeThread()
			return m, m.maybePaginate()
		}
		return m, m.closeRoom()
	case keyMatches(key, nav.Up):
		m.setCursor(m.cursorIndex() - 1)
		m.scrollToCursor()
		return m, m.maybePaginate()
	case keyMatches(key, nav.Down):
		m.setCursor(m.cursorIndex() + 1)
		m.scrollToCursor()
		return m, m.maybePaginate()
	case keyMatches(key, nav.Top):
		m.setCursor(0)
		m.scroll = total
	case keyMatches(key, nav.Bottom):
		m.setCursor(len(m.timeline) - 1)
		m.scroll = 0
	case keyMatches(key, nav.GoPageUp):
		m.scroll += page
	case keyMatches(key, nav.GoPageDown):
		m.scroll -= page
	case keyMatches(key, nav.GoHalfPageUp):
		m.scroll += page / 2
	case keyMatches(key, nav.GoHalfPageDown):
		m.scroll -= page / 2
	default:
		return m, nil
	}

	m.scroll = clamp(m.scroll, 0, total-page)
	m.cursorToView()
	return m, m.maybePaginate()
}

// --- LOGIN ---

func (m *model) updateLoginInputs(msg tea.Msg) tea.Cmd {
	cmds := make([]tea.Cmd, len(m.loginInputs))
	for i := range m.loginInputs {
		m.loginInputs[i], cmds[i] = m.loginInputs[i].Update(msg)
	}
	return tea.Batch(cmds...)
}

func (m model) loginFields() int {
	if m.loginType != loginPassword {
		return 2 // No password field
	}
	return 3
}

func (m model) loginKeys(msg tea.Msg) (tea.Model, tea.Cmd) {
	key := keyOf(msg)

	// Waiting for the browser approval: only cancel works
	if m.browser != nil || m.loading {
		if key == "esc" && m.browser != nil {
			m.browserCancel()
			m.browser, m.browserCancel, m.loading = nil, nil, false
		}
		return m, nil
	}

	switch key {
	case "enter":
		homeserver := strings.TrimSpace(m.loginInputs[inputHomeserver].Value())
		user := strings.TrimSpace(m.loginInputs[inputUser].Value())
		password := m.loginInputs[inputPassword].Value()
		m.loginErr = ""

		if m.loginType != loginPassword {
			if homeserver == "" && user == "" {
				m.loginErr = "Enter a homeserver or a user ID"
				return m, nil
			}
			m.loading = true
			if m.loginType == loginSSO {
				return m, startSSOCmd(homeserver, user)
			}
			return m, startOAuthCmd(homeserver, user)
		}

		if user == "" || password == "" {
			m.loginErr = "User and password are required"
			return m, nil
		}
		m.loading = true
		return m, loginPasswordCmd(homeserver, user, password)

	case "up", "shift+tab":
		m.loginFocus = (m.loginFocus - 1 + m.loginFields()) % m.loginFields()

	case "down", "tab":
		m.loginFocus = (m.loginFocus + 1) % m.loginFields()

	case "ctrl+t":
		m.loginType = (m.loginType + 1) % loginTypeCount
		m.loginInputs[inputPassword].SetValue("")
		m.loginFocus = min(m.loginFocus, m.loginFields()-1)

	default:
		var cmd tea.Cmd
		m.loginInputs[m.loginFocus], cmd = m.loginInputs[m.loginFocus].Update(msg)
		return m, cmd
	}

	for i := range m.loginInputs {
		if i == m.loginFocus {
			m.loginInputs[i].Focus()
		} else {
			m.loginInputs[i].Blur()
		}
	}
	return m, textinput.Blink
}
