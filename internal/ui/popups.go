package ui

import (
	"fmt"

	tea "charm.land/bubbletea/v2"
	"git.punjwani.pm/Mattia/MxTUI/internal/config"
	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
	"github.com/charmbracelet/x/ansi"
)

func (m model) confirmDeleteKeys(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "y", "enter":
		target := m.confirmDelete
		m.confirmDelete = ""
		return m, redactCmd(m.client, m.openRoom, target)
	case "r":
		target := m.confirmDelete
		m.confirmDelete = ""
		return m, m.rs.ask(promptDelete, m.openRoom, target)
	case "n", "esc", "q":
		m.confirmDelete = ""
	}
	return m, nil
}

func (m model) deletePopup() string {
	body := []string{"Everyone in the room sees it as deleted."}
	if i := indexOf(m.timeline, m.confirmDelete); i >= 0 {
		msg := &m.timeline[i]
		text := matrix.OneLine(msg.SenderName + ": " + preview(msg))
		body = append([]string{subtleStyle.Render(ansi.Truncate(text, m.popupWidth(popupText), "…")), ""}, body...)
	}
	return m.popup(popupText, boldStyle.Render("Delete message?"), body, "[y] Delete", "[r] Give a reason", "[n] Cancel")
}

func (m model) logoutPopup() string {
	return m.popup(popupText, boldStyle.Render("Log out?"),
		[]string{"This signs out this session and wipes local state."}, "[y] Log out", "[n] Cancel")
}

// reactKeys: 1-9 pick a recent emoji, or type one (or a :shortcode:) and
// press enter.
func (m model) reactKeys(msg tea.Msg) (tea.Model, tea.Cmd) {
	key := keyOf(msg)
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
	body := append(flow(recent, m.popupWidth(popupText)), "", m.reactInput.View())
	return m.popup(popupText, boldStyle.Render("React"), body, "[1-9] Pick", "[enter] Send typed", "[esc] Cancel")
}
