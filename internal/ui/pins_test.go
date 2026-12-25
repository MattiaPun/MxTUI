package ui

import (
	"strings"
	"testing"

	"github.com/MattiaPun/MxTUI/internal/matrix"
	"github.com/charmbracelet/x/ansi"
)

func TestPinnedPopup(t *testing.T) {
	m := roomWithTimeline(t, bobMsg, myMsg)
	m.rooms[0].Pinned = []string{"$gone", "$1"}
	if view := ansi.Strip(m.render()); !strings.Contains(view, "2 pinned") {
		t.Error("header lacks the number of pins")
	}
	if _, cmd := update(t, m, "p"); cmd == nil {
		t.Error("p does nothing on a message")
	}

	cmd := m.openPinned()
	if cmd == nil || m.rs.popup != ropPinned || !m.rs.loading {
		t.Fatalf("popup=%d loading=%v", m.rs.popup, m.rs.loading)
	}
	m = feed(m, pinnedMsg{room: "!b", msgs: []matrix.Message{myMsg}})
	if !m.rs.loading {
		t.Error("took the pins of another room")
	}
	m = feed(m, pinnedMsg{room: "!a", msgs: []matrix.Message{bobMsg, {ID: "$gone", Body: "message not available"}}})
	shows(t, "pinned", m, "Pinned in a", "Bob hi", "message not available")

	// One that cannot be read stays selectable, to unpin it
	down, _ := update(t, m, "j", "enter")
	if down.rs.popup != ropPinned || down.rs.err == "" {
		t.Errorf("popup=%d err=%q", down.rs.popup, down.rs.err)
	}
	if down, cmd = update(t, down, "p"); !down.rs.busy || cmd == nil {
		t.Error("p does not unpin")
	}

	m.jumpTo("!b", matrix.Message{}) // Elsewhere: the jump comes back
	m.timeline = nil
	m, _ = update(t, m, "enter")
	if m.rs.popup != ropNone || m.openRoom != "!a" || m.jump.event != "$1" {
		t.Errorf("popup=%d room=%s jump=%+v", m.rs.popup, m.openRoom, m.jump)
	}
}
