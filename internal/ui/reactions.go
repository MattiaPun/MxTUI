package ui

import (
	"slices"
	"strings"

	"github.com/MattiaPun/MxTUI/internal/config"
	"github.com/MattiaPun/MxTUI/internal/matrix"
)

// The popup that says who reacted to a message.

var reactionHints = []string{"[up/down] Scroll", "[esc] Close"}

// reactionRows is how many lines of the list the popup shows.
func (m model) reactionRows(width int) int { // Around them: title, and a blank on each side
	return max(m.popupHeight()-3-len(flow(reactionHints, width)), 1)
}

// reactionLines lists each reaction of the message with the names of its
// senders. It reads the timeline, so the popup follows what sync brings.
func (m model) reactionLines(width int) []string {
	msg := m.loaded(m.rs.user)
	if msg == nil {
		return []string{subtleStyle.Render("The message is not loaded")}
	}
	if len(msg.Reactions) == 0 {
		return []string{subtleStyle.Render("No reactions")}
	}
	var lines []string
	for _, re := range msg.Reactions {
		var users []string
		for _, user := range re.Events {
			users = append(users, user)
		}
		slices.Sort(users)
		users = slices.Compact(users) // Two clients may send the same one
		for j, user := range users {
			users[j] = m.client.Name(m.rs.room, user)
		}
		lines = append(lines, wrap(matrix.OneLine(re.Key)+"  "+strings.Join(users, ", "), width)...)
	}
	return lines
}

func (m *model) reactionKeys(key string) {
	s := &m.rs
	nav := config.AppConfig.Keybinds.Navigation
	width := m.popupWidth(popupText)
	end := max(len(m.reactionLines(width))-m.reactionRows(width), 0) // Last offset that scrolls
	s.idx = min(s.idx, end)                                          // The list or the screen may have changed
	switch {
	case keyMatches(key, nav.Up):
		s.idx = max(s.idx-1, 0)
	case keyMatches(key, nav.Down):
		s.idx = min(s.idx+1, end)
	}
}
