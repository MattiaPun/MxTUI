package ui

import (
	"context"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
	"git.punjwani.pm/Mattia/MxTUI/internal/config"
	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
	"github.com/charmbracelet/x/ansi"
)

// Pinned messages: the pin key, and the popup that lists them.

type pinnedMsg struct {
	room string
	msgs []matrix.Message
}

// togglePin pins a message of the open room, or unpins it.
func (m *model) togglePin(eventID string) tea.Cmd {
	client, room := m.client, m.openRoom
	data := m.openRoomData()
	if client == nil || data == nil {
		return nil
	}
	on, status := !slices.Contains(data.Pinned, eventID), "unpinned"
	if on {
		status = "pinned"
	}
	return action(status, func(ctx context.Context) error { return client.Pin(ctx, room, eventID, on) })
}

func (m *model) openPinned() tea.Cmd {
	client, room, s := m.client, m.openRoom, &m.rs
	if client == nil || room == "" {
		return nil
	}
	s.open(ropPinned, room)
	s.pinned, s.idx, s.loading = nil, 0, true
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		return pinnedMsg{room: room, msgs: client.Pinned(ctx, room)}
	}
}

func (m *model) pinnedKeys(key string) tea.Cmd {
	s := &m.rs
	kb := config.AppConfig.Keybinds
	switch {
	case keyMatches(key, kb.Navigation.Up):
		s.idx = max(s.idx-1, 0)
	case keyMatches(key, kb.Navigation.Down):
		s.idx = clamp(s.idx+1, 0, len(s.pinned)-1)
	}
	if s.idx >= len(s.pinned) {
		return nil
	}
	msg := s.pinned[s.idx]
	client, room := m.client, s.room
	switch {
	case keyMatches(key, kb.Navigation.Select):
		if msg.Sender == "" {
			s.err = "This message cannot be read"
			return nil
		}
		s.open(ropNone, "")
		return m.jumpTo(room, msg)
	case keyMatches(key, kb.Messages.Pin):
		s.busy, s.err = true, ""
		return memberCmd("unpinned", func(ctx context.Context) error { return client.Pin(ctx, room, msg.ID, false) })
	}
	return nil
}

func (m model) pinnedLines(width, rows int) []string {
	s := m.rs
	switch {
	case s.loading:
		return []string{subtleStyle.Render("Loading...")}
	case len(s.pinned) == 0:
		return []string{subtleStyle.Render("No pinned messages")}
	}
	var lines []string
	start := clamp(s.idx-rows+1, 0, len(s.pinned)-1)
	for i := start; i < min(start+rows, len(s.pinned)); i++ {
		msg := &s.pinned[i]
		cursor := "  "
		if i == s.idx {
			cursor = cursorFocusedStyle.Render("> ")
		}
		text := subtleStyle.Render(msg.Body)
		if msg.Sender != "" {
			text = subtleStyle.Render(shortDate(msg.Time.Local(), time.Now())) + " " +
				nickStyle(msg.Sender).Render(matrix.OneLine(msg.SenderName)) + " " + matrix.OneLine(preview(msg))
		}
		lines = append(lines, cursor+ansi.Truncate(text, max(width-2, 1), "…"))
	}
	return lines
}
