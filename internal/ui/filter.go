package ui

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/MattiaPun/MxTUI/internal/config"
	"github.com/MattiaPun/MxTUI/internal/matrix"
)

// roomList is what the room list shows: the rooms of the selected space
// after the live filter, grouped by section.
func (m model) roomList() []matrix.Room {
	query := strings.ToLower(m.roomQuery())
	var out []matrix.Room
	for _, r := range m.rooms {
		if !m.inSpace(r) {
			continue
		}
		if roomMatches(r, query) {
			out = append(out, r)
		}
	}
	slices.SortStableFunc(out, func(a, b matrix.Room) int { return section(a) - section(b) })
	return out
}

// roomMatches reports whether a room fits a filter, given in lower case.
func roomMatches(r matrix.Room, query string) bool {
	return query == "" || strings.Contains(strings.ToLower(r.Name), query) || strings.Contains(strings.ToLower(r.Alias), query)
}

// filterKeys edits the filter line. Every key filters at once: it is local,
// so it needs no debounce. The first key loads every room into the client.
// enter keeps the filter, esc clears it.
func (m model) filterKeys(msg tea.Msg) (tea.Model, tea.Cmd) {
	key := keyOf(msg)
	kb := config.AppConfig.Keybinds
	switch {
	case keyMatches(key, kb.Search.FilterNext), keyMatches(key, kb.Search.FilterPrev):
		if keyMatches(key, kb.Search.FilterNext) {
			m.search.cycle(1)
		} else {
			m.search.cycle(-1)
		}
		if m.client != nil {
			m.client.LoadAllRooms() // Hits in rooms the client does not know are left out
		}
		return m, nil
	case m.search.mode != searchRooms:
		return m, m.searchKeys(msg)
	case keyMatches(key, kb.Global.Back):
		var selected string
		if rooms := m.roomList(); m.cursorRooms < len(rooms) {
			selected = rooms[m.cursorRooms].ID
		}
		m.filter.Reset()
		m.selectRoom(selected) // It has another place in the whole list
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
