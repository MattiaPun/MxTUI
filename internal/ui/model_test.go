package ui

import (
	"testing"

	"github.com/MattiaPun/MxTUI/internal/config"
	"github.com/MattiaPun/MxTUI/internal/matrix"
	tea "github.com/charmbracelet/bubbletea"
)

func testModel(t *testing.T) model {
	t.Helper()
	if err := config.LoadConfig(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	InitStyles()
	config.AppCredentials.Account = config.Account{Homeserver: "https://example.org", UserID: "@me:example.org", AccessToken: "tok"}
	m := InitialModel(func(tea.Msg) {})
	if m.viewMode != viewMain {
		t.Fatalf("saved session should skip login, viewMode=%d", m.viewMode)
	}
	next, _ := m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	return next.(model)
}

func press(t *testing.T, m model, keys ...string) (model, tea.Cmd) {
	t.Helper()
	var cmd tea.Cmd
	for _, k := range keys {
		var next tea.Model
		msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		if k == "enter" {
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		}
		if k == "esc" {
			msg = tea.KeyMsg{Type: tea.KeyEsc}
		}
		next, cmd = m.Update(msg)
		m = next.(model)
	}
	return m, cmd
}

func TestRoomSelectionSurvivesReorder(t *testing.T) {
	m := testModel(t)
	rooms := []matrix.Room{{ID: "!a", Name: "a"}, {ID: "!b", Name: "b"}, {ID: "!c", Name: "c"}}
	next, _ := m.Update(matrix.UpdateMsg{Rooms: rooms, Mode: matrix.ModeSliding})
	m = next.(model)

	m, _ = press(t, m, "j")
	if m.cursorRooms != 1 {
		t.Fatalf("cursor=%d, want 1", m.cursorRooms)
	}

	// !b moves to the top after new activity: the cursor follows it
	next, _ = m.Update(matrix.UpdateMsg{Rooms: []matrix.Room{rooms[1], rooms[0], rooms[2]}, Mode: matrix.ModeSliding})
	m = next.(model)
	if m.rooms[m.cursorRooms].ID != "!b" {
		t.Errorf("cursor on %s, want !b", m.rooms[m.cursorRooms].ID)
	}
}

func TestOpenRoomStartsPagination(t *testing.T) {
	m := testModel(t)
	next, _ := m.Update(matrix.UpdateMsg{Rooms: []matrix.Room{{ID: "!a", Name: "a"}}, Mode: matrix.ModeSliding})
	m = next.(model)

	m, cmd := press(t, m, "enter")
	if m.openRoom != "!a" || m.focus != focusTimeline {
		t.Fatalf("openRoom=%q focus=%d", m.openRoom, m.focus)
	}
	if !m.paginating || cmd == nil {
		t.Error("empty timeline should load history")
	}

	// A failed page stops the loop instead of retrying forever
	next, _ = m.Update(paginateResultMsg{roomID: "!a", err: errTest})
	m = next.(model)
	if m.paginating || !m.atStart["!a"] {
		t.Errorf("paginating=%v atStart=%v", m.paginating, m.atStart["!a"])
	}
}

func TestMultiKeyTop(t *testing.T) {
	m := testModel(t)
	rooms := make([]matrix.Room, 10)
	for i := range rooms {
		rooms[i] = matrix.Room{ID: string(rune('a' + i))}
	}
	next, _ := m.Update(matrix.UpdateMsg{Rooms: rooms})
	m = next.(model)

	m, _ = press(t, m, "G")
	if m.cursorRooms != 9 {
		t.Fatalf("G: cursor=%d", m.cursorRooms)
	}
	m, _ = press(t, m, "g", "g")
	if m.cursorRooms != 0 {
		t.Errorf("gg: cursor=%d", m.cursorRooms)
	}
}

type testErr string

func (e testErr) Error() string { return string(e) }

const errTest = testErr("boom")
