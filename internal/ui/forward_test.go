package ui

import (
	"testing"

	"github.com/MattiaPun/MxTUI/internal/matrix"
)

func TestForwardPopup(t *testing.T) {
	m := roomWithTimeline(t, bobMsg, myMsg)

	for _, msg := range []matrix.Message{
		{ID: "$p", Kind: matrix.KindPoll}, {ID: "$s", Kind: matrix.KindState},
		{ID: "$d", Kind: matrix.KindRedacted}, {ID: "$e", Kind: matrix.KindEncrypted}, {ID: "t", Pending: true},
	} {
		next := roomWithTimeline(t, msg)
		if next, _ = update(t, next, "F"); next.rs.popup != ropNone || next.status == "" {
			t.Errorf("%+v: popup=%d", msg, next.rs.popup)
		}
	}

	m, _ = update(t, m, "F")
	shows(t, "picker", m, "Forward to", "> a", "bees")
	m, _ = update(t, m, "bee")
	if rooms := m.forwardRooms(); len(rooms) != 1 || rooms[0].ID != "!b" || m.rs.target != "!b" {
		t.Fatalf("filtered: %+v target=%s", rooms, m.rs.target)
	}
	next, cmd := update(t, m, "enter")
	if next.rs.popup != ropNone || cmd == nil {
		t.Errorf("plain to plain: popup=%d", next.rs.popup)
	}

	// The pick follows the room, not its place in the list
	m, _ = update(t, roomWithTimeline(t, bobMsg), "F", "down")
	m.rooms = []matrix.Room{m.rooms[1], m.rooms[0]}
	if rooms := m.forwardRooms(); rooms[m.forwardIndex(rooms)].ID != "!b" {
		t.Error("the reorder moved the pick")
	}

	// Out of encryption: asks first, and enter is not a yes
	m = roomWithTimeline(t, bobMsg)
	m.rooms[0].Encrypted = true
	m, _ = update(t, m, "F", "down", "enter")
	if m.rs.popup != ropForwardOK {
		t.Fatalf("no confirmation: popup=%d", m.rs.popup)
	}
	shows(t, "confirm", m, "Forward without encryption?", "bees is not encrypted")
	if m, cmd = update(t, m, "enter"); m.rs.popup != ropForwardOK || cmd != nil {
		t.Error("enter confirmed")
	}
	if no, cmd := update(t, m, "n"); no.rs.popup != ropNone || cmd != nil {
		t.Error("n sends")
	}
	if yes, cmd := update(t, m, "y"); yes.rs.popup != ropNone || cmd == nil {
		t.Error("y does not send")
	}

	// Into encryption: no question
	m = roomWithTimeline(t, bobMsg)
	m.rooms[0].Encrypted, m.rooms[1].Encrypted = true, true
	if m, cmd = update(t, m, "F", "down", "enter"); m.rs.popup != ropNone || cmd == nil {
		t.Errorf("encrypted to encrypted: popup=%d", m.rs.popup)
	}
}
