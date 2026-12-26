package ui

import (
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
)

// Update handles a message, fits the inputs to the layout, then loads the
// pictures that came into view.
func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	m, ok := next.(model)
	if !ok {
		return next, cmd
	}
	m.fitInputs()
	if art := m.loadArt(); art != nil {
		cmd = tea.Batch(cmd, art)
	}
	return m, cmd
}

// fitInputs keeps every input inside its box. It runs after each update, not
// in View: the inputs scroll their text by the width they have in Update.
func (m *model) fitInputs() {
	if m.width == 0 {
		return
	}
	fit := func(in *textinput.Model, width int) {
		if w := max(width-lipgloss.Width(in.Prompt)-1, 1); w != in.Width() { // One cell for the cursor
			in.SetWidth(w)
			in.SetCursor(in.Position()) // Scroll the text to the new width
		}
	}
	l, popup := m.layout(), m.popupWidth(popupText)
	m.composer.SetWidth(max(m.composerWidth(), 1))
	fit(&m.filter, l.listW-2)
	fit(&m.reactInput, popup)
	fit(&m.e2ee.input, popup)
	fit(&m.rs.input, popup)
	for row, in := range m.rs.form {
		fit(&in, popup-createLabel)
		m.rs.form[row] = in
	}
	for i := range m.loginInputs {
		fit(&m.loginInputs[i], min(45, m.width-loginBoxStyle.GetHorizontalFrameSize()))
	}
}

func (m model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if next, cmd, ok := m.handleE2EEMsg(msg); ok {
		return next, cmd
	}

	if next, cmd, ok := m.handleRoomMsg(msg); ok {
		return next, cmd
	}

	switch msg := msg.(type) {

	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		if m.threadRoot != "" && m.layout().threadW == 0 {
			m.setPane(true) // It takes the place of the room
		}
		m.fitInputs() // The height of the composer decides what fits above it
		for range 2 { // The active pane and the other one
			lines, _ := m.timelineRows()
			m.clampScroll(len(lines))
			m.swapPane()
		}
		if m.focus == focusRail && !m.railShown() {
			m.focus = focusRooms
		}
		m.fixRoomsOffset()
		return m, m.maybePaginate()

	case tea.BackgroundColorMsg:
		InitStyles(msg.IsDark())
		m.composer.SetStyles(composerStyles())
		clear(m.bodies) // Drawn in the old colors
		return m, nil

	case tea.ModeReportMsg:
		if msg.Mode == ansi.ModeUnicodeCore { // The same test as in Bubble Tea
			joinsEmoji = msg.Value == ansi.ModeReset || msg.Value == ansi.ModeSet || msg.Value == ansi.ModePermanentlySet
		}
		return m, nil

	case tea.ColorProfileMsg:
		hasColor = msg.Profile > colorprofile.ASCII
		return m, nil

	case tea.ImageSupportMsg:
		m.art.setSupport(msg)
		return m, nil

	case tea.MouseMsg:
		return m.handleMouse(msg)

	case tea.KeyPressMsg, tea.PasteMsg:
		return m.handleKeys(msg)

	case artMsg:
		if msg.store == m.art {
			m.keepView(func() {
				m.swapPane() // Both panes may show it
				m.keepView(func() { m.art.done(msg) })
				m.swapPane()
			})
		}
		return m, nil

	case pasteMsg:
		return m, m.handlePaste(msg)

	case threadMsg:
		m.handleThread(msg)
		return m, nil

	case tea.FocusMsg:
		m.blurred = false
		return m, m.markRead()

	case tea.BlurMsg:
		m.blurred = true
		m.leaveLine()
		return m, nil

	case jumpMsg:
		return m, m.handleJump(msg)

	case openNoticeMsg:
		return m, m.openNotice(msg)

	case searchMsg:
		return m, m.handleSearch(msg)

	case editorMsg:
		return m, m.handleEditor(msg)

	case matrix.UpdateMsg:
		return m.handleSyncUpdate(msg)

	case loginResultMsg:
		return m.handleLoginResult(msg)

	case browserStartedMsg:
		return m.handleBrowserStarted(msg)

	case paginateResultMsg:
		return m.handlePaginateResult(msg)

	case logoutResultMsg:
		return m.handleLogoutResult(msg)

	case actionResultMsg:
		return m.handleActionResult(msg)
	}

	return m, m.updateInput(msg)
}

// updateInput gives messages such as a cursor blink to the input in use. The
// order is that of handleKeys.
func (m *model) updateInput(msg tea.Msg) (cmd tea.Cmd) {
	switch {
	case m.viewMode == viewLogin:
		return m.updateLoginInputs(msg)
	case m.e2ee.active():
		m.e2ee.input, cmd = m.e2ee.input.Update(msg)
	case m.reacting:
		m.reactInput, cmd = m.reactInput.Update(msg)
	case m.rs.popup == ropCreate:
		if in, ok := m.rs.form[m.rs.row]; ok {
			m.rs.form[m.rs.row], cmd = in.Update(msg)
		}
	case m.rs.popup != ropNone:
		m.rs.input, cmd = m.rs.input.Update(msg)
	case m.filtering:
		m.filter, cmd = m.filter.Update(msg)
	case m.focus == focusComposer:
		m.composer, cmd = m.composer.Update(msg)
	}
	return cmd
}
