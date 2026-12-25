package ui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
)

func click(t *testing.T, m model, button tea.MouseButton, x, y int) model {
	t.Helper()
	mouse := tea.Mouse{Button: button, X: x, Y: y}
	if button == tea.MouseLeft {
		m, _ = sendMsg(t, m, tea.MouseClickMsg(mouse))
	} else {
		m, _ = sendMsg(t, m, tea.MouseWheelMsg(mouse))
	}
	return m
}

func TestMouse(t *testing.T) {
	var msgs []matrix.Message
	for i := range 80 {
		msgs = append(msgs, matrix.Message{ID: "$" + string(rune('A'+i)), Sender: "@bob:example.org", SenderName: "Bob", Body: "x"})
	}
	m := roomWithTimeline(t, msgs...) // 140x40 with a rail and one line per message
	bottom := m.layout().timelineH    // Last line of the timeline

	m = click(t, m, tea.MouseLeft, 60, bottom-3)
	if got := m.cursorIndex(); got != 76 || m.focus != focusTimeline {
		t.Errorf("click selected message %d, focus %d", got, m.focus)
	}
	m = click(t, m, tea.MouseWheelUp, 60, 10)
	if m.scroll != wheelLines {
		t.Errorf("scroll=%d", m.scroll)
	}
	m = click(t, m, tea.MouseWheelDown, 60, 10)
	m = click(t, m, tea.MouseWheelDown, 60, 10)
	if m.scroll != 0 {
		t.Errorf("scroll=%d past the bottom", m.scroll)
	}
	m = click(t, m, tea.MouseLeft, 60, 37)
	if m.focus != focusComposer {
		t.Errorf("focus=%d, want the composer", m.focus)
	}
	m = click(t, m, tea.MouseLeft, 10, 5) // Second room
	if m.openRoom != "!b" {
		t.Errorf("open=%q", m.openRoom)
	}
	m.showHelp = true
	if m = click(t, m, tea.MouseLeft, 10, 4); m.openRoom != "!b" {
		t.Error("a click went through a popup")
	}
	for x := -1; x < 145; x += 3 { // No click may panic
		for y := -1; y < 45; y++ {
			m.showHelp = false
			m = click(t, m, tea.MouseLeft, x, y)
			m = click(t, m, tea.MouseWheelUp, x, y)
		}
	}
}

// A finished search shows the room list again: it takes the mouse.
func TestMouseAfterSearch(t *testing.T) {
	m := roomWithTimeline(t, bobMsg)
	m.focus = focusRooms
	m.search = searchState{mode: searchPeople, query: "x"}
	m.showRoom(m.rooms[1])
	if m = click(t, m, tea.MouseLeft, 10, 4); m.openRoom != "!a" {
		t.Error("a click opens no room")
	}
}
