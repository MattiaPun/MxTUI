package ui

import (
	"slices"

	tea "charm.land/bubbletea/v2"
	"git.punjwani.pm/Mattia/MxTUI/internal/config"
	"git.punjwani.pm/Mattia/MxTUI/internal/format"
	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
	"github.com/charmbracelet/x/ansi"
)

// openLinks opens the link of a message, or a list to pick from.
func (m *model) openLinks(msg *matrix.Message) tea.Cmd {
	var links []string
	if msg != nil {
		links = format.Links(msg.HTML, msg.Body, m.revealed[msg.ID])
	}
	switch len(links) {
	case 0:
		m.status = "no file or link in this message"
		return nil
	case 1:
		return m.openLink(links[0])
	}
	m.rs.open(ropLinks, m.openRoom)
	m.rs.links, m.rs.idx = links, 0
	return nil
}

// openLink opens rooms and messages here, and the rest in the browser.
func (m *model) openLink(href string) tea.Cmd {
	link, ok := matrix.ParseLink(href)
	if !ok {
		m.status = "opened " + href
		return openBrowser(href)
	}
	i := slices.IndexFunc(m.rooms, func(r matrix.Room) bool { return r.ID == link.Room || r.Alias == link.Room })
	if i < 0 {
		m.rs.askJoin(link.Room, link.Via)
		return nil
	}
	room := m.rooms[i]
	switch {
	case room.Invite:
		m.rs.open(ropInvite, room.ID)
		return nil
	case room.Space:
		m.selectSpace(room.ID)
		m.focus = focusRooms
		return nil
	case link.Event != "":
		return m.jumpToEvent(room.ID, link.Event)
	}
	return m.goToRoom(room)
}

func (m *model) linkKeys(key string) tea.Cmd {
	s := &m.rs
	nav := config.AppConfig.Keybinds.Navigation
	switch {
	case keyMatches(key, nav.Up):
		s.idx = max(s.idx-1, 0)
	case keyMatches(key, nav.Down):
		s.idx = min(s.idx+1, len(s.links)-1)
	case keyMatches(key, nav.Select):
		href := s.links[s.idx]
		s.open(ropNone, "")
		return m.openLink(href)
	}
	return nil
}

func (s roomState) linkLines(width, rows int) []string {
	var lines []string
	start := max(s.idx-rows+1, 0)
	for i := start; i < min(start+rows, len(s.links)); i++ {
		cursor := "  "
		if i == s.idx {
			cursor = cursorFocusedStyle.Render("> ")
		}
		lines = append(lines, cursor+ansi.Truncate(matrix.OneLine(s.links[i]), width-2, "…"))
	}
	return lines
}
