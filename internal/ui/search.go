package ui

import (
	"context"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"git.punjwani.pm/Mattia/MxTUI/internal/config"
	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
	"github.com/charmbracelet/x/ansi"
)

// The filter line of the room list has modes. Rooms filters the list while
// typing, see filter.go. The others ask the server on enter and show the
// results in place of the list.

const (
	searchRooms = iota
	searchMessages
	searchPeople
	searchDirectory
	searchModes
)

var searchNames = [searchModes]string{"Rooms", "Messages", "People", "Directory"}

type searchState struct {
	mode    int
	query   string // The one the results belong to
	loading bool
	err     string
	idx     int

	searchResults
}

// searchResults has one list filled, by mode.
type searchResults struct {
	hits   []matrix.Hit
	people []matrix.Member
	rooms  []matrix.PublicRoom
}

type searchMsg struct {
	mode  int
	query string
	searchResults
	err error
}

func (s searchState) title() string { return "< " + searchNames[s.mode] + " >" }

func (r searchResults) count() int { return len(r.hits) + len(r.people) + len(r.rooms) }

// cycle goes to another mode. The typed text stays, the results do not.
func (s *searchState) cycle(delta int) {
	*s = searchState{mode: (s.mode + delta + searchModes) % searchModes}
}

func (m *model) closeSearch() {
	m.filter.Reset()
	m.filter.Blur()
	m.filtering = false
	m.search = searchState{}
}

// roomQuery is the live filter of the room list.
func (m model) roomQuery() string {
	if m.search.mode != searchRooms {
		return ""
	}
	return strings.TrimSpace(m.filter.Value())
}

func searchCmd(client *matrix.Client, mode int, query string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		msg := searchMsg{mode: mode, query: query}
		switch mode {
		case searchMessages:
			msg.hits, msg.err = client.SearchMessages(ctx, query)
		case searchPeople:
			msg.people, msg.err = client.SearchUsers(ctx, query)
			msg.people = slices.DeleteFunc(addTypedUser(msg.people, query), func(p matrix.Member) bool { return p.ID == client.UserID() })
		case searchDirectory:
			msg.rooms, msg.err = client.Directory(ctx, query)
		}
		return msg
	}
}

// addTypedUser offers a full user ID that the directory does not know, such
// as one of another server.
func addTypedUser(people []matrix.Member, query string) []matrix.Member {
	known := func(p matrix.Member) bool { return p.ID == query }
	if !strings.HasPrefix(query, "@") || !strings.Contains(query, ":") || slices.ContainsFunc(people, known) {
		return people
	}
	return append([]matrix.Member{{ID: query}}, people...)
}

func (m *model) handleSearch(msg searchMsg) tea.Cmd {
	s := &m.search
	if msg.mode != s.mode || msg.query != s.query || !s.loading {
		return nil // An older search
	}
	s.loading, s.idx, s.searchResults = false, 0, msg.searchResults
	if msg.err != nil {
		s.err = msg.err.Error()
	}
	return nil
}

// searchKeys: enter searches changed words, or opens the selected result.
func (m *model) searchKeys(msg tea.Msg) tea.Cmd {
	s := &m.search
	key := keyOf(msg)
	switch {
	case keyMatches(key, config.AppConfig.Keybinds.Global.Back):
		m.closeSearch()
		return nil
	case key == "up":
		s.idx = max(s.idx-1, 0)
		return nil
	case key == "down":
		s.idx = clamp(s.idx+1, 0, s.count()-1)
		return nil
	case key != "enter":
		var cmd tea.Cmd
		m.filter, cmd = m.filter.Update(msg)
		return cmd
	}

	value := strings.TrimSpace(m.filter.Value())
	if value == "" || s.loading && value == s.query {
		return nil
	}
	if value != s.query || s.count() == 0 { // Nothing found or an error: try again
		if s.mode == searchDirectory && (strings.HasPrefix(value, "#") || strings.HasPrefix(value, "!")) {
			m.leaveSearch()
			return joinCmd(m.client, value)
		}
		*s = searchState{mode: s.mode, query: value, loading: true}
		return searchCmd(m.client, s.mode, value)
	}
	m.leaveSearch()
	switch s.mode {
	case searchMessages:
		hit := s.hits[s.idx]
		return m.jumpTo(hit.RoomID, hit.Msg)
	case searchPeople:
		return dmCmd(m.client, s.people[s.idx].ID)
	}
	return m.openPublic(s.rooms[s.idx])
}

// leaveSearch shows the room list again and keeps the results for the next
// time.
func (m *model) leaveSearch() {
	m.filtering = false
	m.filter.Blur()
	m.status = ""
}

// searchContent replaces the room list in the modes that ask the server.
func (m model) searchContent(width int) string {
	s := m.search
	lines := []string{lipgloss.NewStyle().Bold(true).Render(s.title()), m.filter.View(), ""}
	height := m.roomListHeight()
	note := func(text string) { lines = append(lines, wrap(subtleStyle.Render(text), width)...) }

	if s.err != "" {
		text := wrap(warningStyle.Render(matrix.OneLine(s.err)), width)
		text = text[:min(len(text), 3)]
		lines = append(lines, text...)
		height -= len(text)
	}
	switch {
	case s.loading:
		note("Searching...")
	case s.query == "":
		kb := config.AppConfig.Keybinds.Search
		note("enter searches, " + join(kb.FilterPrev) + " and " + join(kb.FilterNext) + " change what for")
		if s.mode == searchDirectory {
			note("server:matrix.org before the words asks another server")
		}
	case s.count() == 0 && s.err == "":
		note("Nothing found")
	}

	visible := max(height/2, 1)
	start := max(s.idx-visible+1, 0)
	for i := start; i < min(start+visible, s.count()); i++ {
		first, second := s.row(i)
		cursor := "  "
		if i == s.idx {
			cursor = cursorFocusedStyle.Render("> ")
		}
		lines = append(lines, cursor+ansi.Truncate(first, width-2, "…"), "  "+subtleStyle.Render(ansi.Truncate(second, width-2, "…")))
	}
	return strings.Join(lines, "\n")
}

// shortDate leaves out what is the same as now: the list is narrow.
func shortDate(t, now time.Time) string {
	switch {
	case t.Year() != now.Year():
		return t.Format("2 Jan 2006")
	case t.YearDay() != now.YearDay():
		return t.Format("2 Jan")
	}
	return t.Format(config.AppConfig.App.TimestampFormat)
}

// row is the text of one result, on two lines.
func (s searchState) row(i int) (first, second string) {
	switch s.mode {
	case searchMessages:
		h := s.hits[i]
		// The text has a line of its own: the list is narrow and names are long
		return shortDate(h.Msg.Time.Local(), time.Now()) + " " + h.RoomName + " · " + matrix.OneLine(h.Msg.SenderName), matrix.OneLine(preview(&h.Msg))
	case searchPeople:
		p := s.people[i]
		if p.Name == "" {
			return p.ID, "Start a chat"
		}
		return p.Name, p.ID
	}
	r := s.rooms[i]
	second = plural(r.Members, "member")
	if r.Joined {
		second = "joined"
	}
	if r.Space {
		second = "space · " + second
	}
	if r.Topic != "" {
		second += " · " + matrix.OneLine(r.Topic)
	}
	return matrix.OneLine(r.Name), second
}
