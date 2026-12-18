package ui

import (
	"github.com/MattiaPun/MxTUI/internal/matrix"
	tea "github.com/charmbracelet/bubbletea"
)

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if next, cmd, ok := m.handleE2EEMsg(msg); ok {
		return next, cmd
	}

	switch msg := msg.(type) {

	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.fixRoomsOffset()
		return m, m.maybePaginate()

	case tea.KeyMsg:
		return m.handleKeys(msg)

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
	}

	if m.viewMode == viewLogin {
		return m, m.updateLoginInputs(msg)
	}

	return m, nil
}
