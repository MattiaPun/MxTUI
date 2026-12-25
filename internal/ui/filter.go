package ui

import (
	"slices"
	"strings"

	"github.com/MattiaPun/MxTUI/internal/config"
	"github.com/MattiaPun/MxTUI/internal/matrix"
	tea "github.com/charmbracelet/bubbletea"
)

// roomList is what the room list shows: the rooms of the selected space
// after the live filter, grouped by section.
func (m model) roomList() []matrix.Room {
	query := strings.ToLower(strings.TrimSpace(m.filter.Value()))
	var out []matrix.Room
	for _, r := range m.rooms {
		if !m.inSpace(r) {
			continue
		}
		if query == "" || strings.Contains(strings.ToLower(r.Name), query) || strings.Contains(strings.ToLower(r.Alias), query) {
			out = append(out, r)
		}
	}
	slices.SortStableFunc(out, func(a, b matrix.Room) int { return section(a) - section(b) })
	return out
}

// filterKeys edits the filter line. Every key filters at once: it is local,
// so it needs no debounce. The first key loads every room into the client. enter keeps the filter, esc clears it.
func (m model) filterKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	kb := config.AppConfig.Keybinds
	switch {
	case keyMatches(key, kb.Global.Back):
		m.filter.Reset()
		fallthrough
	case key == "enter":
		m.filtering = false
		m.filter.Blur()
	case key == "up" || key == "down":
		if key == "up" {
			m.cursorRooms--
		} else {
			m.cursorRooms++
		}
	default:
		var cmd tea.Cmd
		m.filter, cmd = m.filter.Update(msg)
		if m.filter.Value() != "" && m.client != nil {
			m.client.LoadAllRooms() // Rooms outside the sliding window must match too
		}
		m.cursorRooms = 0
		m.fixRoomsOffset()
		return m, cmd
	}
	m.fixRoomsOffset()
	return m, nil
}
