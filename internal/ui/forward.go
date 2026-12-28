package ui

import (
	"context"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/MattiaPun/MxTUI/internal/matrix"
	"github.com/charmbracelet/x/ansi"
)

// Forwarding: the forward key, and the popup that picks the room.

func (m *model) openForward(msg *matrix.Message) tea.Cmd {
	if msg == nil {
		return nil
	}
	if !canRelate(msg) || msg.Kind == matrix.KindPoll || msg.Kind == matrix.KindEncrypted {
		m.status = "this message cannot be forwarded"
		return nil
	}
	s := &m.rs
	s.open(ropForward, m.openRoom)
	s.user, s.target = msg.ID, ""
	s.input = newInput("> ")
	s.input.Placeholder = "filter rooms"
	if m.client != nil {
		m.client.LoadAllRooms() // As for the room filter
	}
	if rooms := m.forwardRooms(); len(rooms) > 0 {
		s.target = rooms[0].ID
	}
	return s.input.Focus()
}

// forwardRooms are the joined rooms of every space that fit the filter. A room
// where our power level is too low is listed: the server refuses the message.
func (m model) forwardRooms() []matrix.Room {
	query := strings.ToLower(m.rs.input.Value())
	var out []matrix.Room
	for _, r := range m.rooms {
		if !r.Space && !r.Invite && !moved(&r) && roomMatches(r, query) {
			out = append(out, r)
		}
	}
	return out
}

// forwardIndex is the place of the picked room, the first when it is gone.
func (m model) forwardIndex(rooms []matrix.Room) int {
	return max(slices.IndexFunc(rooms, func(r matrix.Room) bool { return r.ID == m.rs.target }), 0)
}

func (m *model) forwardKeys(msg tea.Msg) tea.Cmd {
	s := &m.rs
	rooms := m.forwardRooms()
	i := m.forwardIndex(rooms)
	if s.target == "" && len(rooms) > 0 {
		s.target = rooms[0].ID // The rooms came after the popup opened: the first looks picked
	}
	switch keyOf(msg) {
	case "up":
		i--
	case "down":
		i++
	case "enter":
		if len(rooms) == 0 {
			return nil
		}
		if s.target != rooms[i].ID { // The picked one left the list: show the new pick first
			s.target = rooms[i].ID
			return nil
		}
		// A source that we do not know counts as encrypted
		if from := m.roomByID(s.room); (from == nil || from.Encrypted) && !rooms[i].Encrypted {
			s.popup = ropForwardOK
			return nil
		}
		return m.forward()
	default:
		was := s.input.Value()
		var cmd tea.Cmd
		s.input, cmd = s.input.Update(msg)
		if s.input.Value() != was {
			s.target = ""
			if rooms = m.forwardRooms(); len(rooms) > 0 {
				s.target = rooms[0].ID
			}
		}
		return cmd
	}
	if len(rooms) > 0 {
		s.target = rooms[clamp(i, 0, len(rooms)-1)].ID
	}
	return nil
}

// forward sends the message to the picked room and closes the popup.
func (m *model) forward() tea.Cmd {
	client, from, id, to := m.client, m.rs.room, m.rs.user, m.rs.target
	status := "forwarded"
	if room := m.roomByID(to); room != nil {
		status += " to " + matrix.OneLine(room.Name)
	}
	m.rs.open(ropNone, "")
	return action(status, func(ctx context.Context) error { return client.Forward(ctx, from, id, to) })
}

func (m model) forwardLines(width, rows int) []string {
	rooms := m.forwardRooms()
	if len(rooms) == 0 {
		return []string{subtleStyle.Render("No rooms found")}
	}
	idx := m.forwardIndex(rooms)
	var lines []string
	start := clamp(idx-rows+1, 0, len(rooms)-1)
	for i := start; i < min(start+rows, len(rooms)); i++ {
		cursor := "  "
		if i == idx {
			cursor = cursorFocusedStyle.Render("> ")
		}
		name := matrix.OneLine(rooms[i].Name)
		mark := ""
		if rooms[i].Encrypted {
			mark = subtleStyle.Render("  encrypted") // Stays when the name is cut
		}
		lines = append(lines, cursor+ansi.Truncate(name, max(width-2-lipgloss.Width(mark), 1), "…")+mark)
	}
	return lines
}
