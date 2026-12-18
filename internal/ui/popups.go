package ui

import (
	"fmt"
	"strings"

	"github.com/MattiaPun/MxTUI/internal/config"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

func (m model) confirmDeleteKeys(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "y", "enter":
		target := m.confirmDelete
		m.confirmDelete = ""
		return m, redactCmd(m.client, m.openRoom, target)
	case "n", "esc", "q":
		m.confirmDelete = ""
	}
	return m, nil
}

func deletePopup() string {
	return popupStyle.Render(lipgloss.JoinVertical(lipgloss.Center,
		lipgloss.NewStyle().Bold(true).Render("Delete message?"),
		"",
		"Everyone in the room sees it as deleted.",
		"",
		subtleStyle.Render("[y] Delete   [n] Cancel"),
	))
}

// reactKeys: 1-9 pick a recent emoji, or type one (or a :shortcode:) and
// press enter.
func (m model) reactKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	pick := ""
	switch {
	case keyMatches(key, config.AppConfig.Keybinds.Global.Back):
		m.reacting = false
		return m, nil
	case key == "enter":
		pick = shortcodeToEmoji(m.reactInput.Value())
	case len(key) == 1 && key >= "1" && key <= "9" && m.reactInput.Value() == "":
		if i := int(key[0] - '1'); i < len(m.recentEmoji) {
			pick = m.recentEmoji[i]
		}
	default:
		var cmd tea.Cmd
		m.reactInput, cmd = m.reactInput.Update(msg)
		return m, cmd
	}
	if pick == "" {
		return m, nil
	}
	m.reacting = false
	m.recentEmoji = useEmoji(m.recentEmoji, pick)
	return m, reactCmd(m.client, m.openRoom, m.reactTarget, pick)
}

func (m model) reactPopup() string {
	var recent []string
	for i, e := range m.recentEmoji {
		recent = append(recent, fmt.Sprintf("%s %s", subtleStyle.Render(fmt.Sprint(i+1)), e))
	}
	return popupStyle.Render(lipgloss.JoinVertical(lipgloss.Left,
		lipgloss.NewStyle().Bold(true).Render("React"),
		"",
		strings.Join(recent, "  "),
		"",
		m.reactInput.View(),
		"",
		subtleStyle.Render("[1-9] Pick   [enter] Send typed   [esc] Cancel"),
	))
}
