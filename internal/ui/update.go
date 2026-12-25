package ui

import (
	"github.com/MattiaPun/MxTUI/internal/matrix"
	tea "github.com/charmbracelet/bubbletea"
)

// Update handles a message, then loads the pictures that came into view.
func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	updated, ok := next.(model)
	if !ok {
		return next, cmd
	}
	if art := updated.loadArt(); art != nil {
		cmd = tea.Batch(cmd, art)
	}
	return updated, cmd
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
		m.composer.SetWidth(m.composerWidth())
		m.composer.SetHeight(m.composerRows())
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

	case tea.MouseMsg:
		return m.handleMouse(msg)

	case tea.KeyMsg:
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

	case threadMsg:
		m.handleThread(msg)
		return m, nil

	case tea.FocusMsg:
		m.blurred = false
		return m, m.markRead()

	case tea.BlurMsg:
		m.blurred = true
		return m, nil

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

	if m.viewMode == viewMain && m.focus == focusComposer {
		var cmd tea.Cmd
		m.composer, cmd = m.composer.Update(msg) // Cursor blink
		return m, cmd
	}

	if m.viewMode == viewLogin {
		return m, m.updateLoginInputs(msg)
	}

	return m, nil
}
