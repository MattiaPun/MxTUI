package ui

import (
	"strings"
	"testing"

	"github.com/MattiaPun/MxTUI/internal/matrix"
	"github.com/charmbracelet/x/ansi"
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

func TestForwardPicker(t *testing.T) {
	m, _ := update(t, roomWithTimeline(t, bobMsg), "F", "down", "down")
	if m.rs.target != "!b" {
		t.Fatalf("down: %s", m.rs.target)
	}
	if m, _ = update(t, m, "up", "up"); m.rs.target != "!a" {
		t.Fatalf("up: %s", m.rs.target)
	}
	m, _ = update(t, m, "down")

	// The picked room leaves the list: enter shows the new pick, and no more
	m.rooms = m.rooms[:1]
	m, cmd := update(t, m, "enter")
	if cmd != nil || m.rs.popup != ropForward || m.rs.target != "!a" {
		t.Errorf("sent to the fallback: popup=%d target=%s", m.rs.popup, m.rs.target)
	}
	if _, cmd = update(t, m, "enter"); cmd == nil {
		t.Error("the second enter does not send")
	}

	m, _ = update(t, m, "zzz")
	shows(t, "no match", m, "No rooms found")
	if m, cmd = update(t, m, "down", "enter"); cmd != nil || m.rs.popup != ropForward || m.rs.target != "" {
		t.Errorf("no match: popup=%d target=%s", m.rs.popup, m.rs.target)
	}
}

// Opened before the rooms arrived: the first enter sends to the shown pick.
func TestForwardRoomsArriveLate(t *testing.T) {
	m := roomWithTimeline(t, bobMsg)
	rooms := m.rooms
	m.rooms = nil
	m, _ = update(t, m, "F")
	m.rooms = rooms
	if m, cmd := update(t, m, "enter"); cmd == nil || m.rs.popup != ropNone {
		t.Errorf("not sent: popup=%d", m.rs.popup)
	}
}

func TestForwardLongNameKeepsEncrypted(t *testing.T) {
	m := roomWithTimeline(t, bobMsg)
	m.rooms[0].Name, m.rooms[0].Encrypted = strings.Repeat("long 日本 ", 40), true
	for _, size := range fitSizes {
		next, _ := update(t, resize(m, size[0], size[1]), "F")
		shows(t, "long name", next, "…  encrypted")
	}
}

func TestForwardConfirmNamesTheFileKey(t *testing.T) {
	file := bobMsg
	file.Kind, file.Media = matrix.KindMedia, &matrix.Media{Type: "file", Name: "a", URL: "mxc://x/a", File: []byte(`{}`)}
	for msg, want := range map[*matrix.Message]bool{&file: true, &bobMsg: false} {
		m := roomWithTimeline(t, *msg)
		m.rooms[0].Encrypted = true
		m, _ = update(t, m, "F", "down", "enter")
		view := strings.Join(strings.Fields(strings.ReplaceAll(ansi.Strip(m.render()), "│", " ")), " ")
		if m.rs.popup != ropForwardOK || strings.Contains(view, "key of the file") != want {
			t.Errorf("want %v: %s", want, view)
		}
		// The pane with the message may not be the active one anymore
		m.pane, m.other = m.other, m.pane
		view = strings.Join(strings.Fields(strings.ReplaceAll(ansi.Strip(m.render()), "│", " ")), " ")
		if strings.Contains(view, "key of the file") != want {
			t.Errorf("other pane, want %v: %s", want, view)
		}
	}
}

func TestForwardFromThread(t *testing.T) {
	m := threadModel(t, 160)
	m, _ = update(t, m, "enter")
	m.timeline = []matrix.Message{{ID: "$root", Body: "topic"}, {ID: "$reply", Body: "last", ThreadRoot: "$root"}}
	m, _ = update(t, m, "F")
	if m.rs.popup != ropForward || m.rs.user != "$reply" || m.rs.room != "!a" {
		t.Fatalf("popup=%d of %s in %s", m.rs.popup, m.rs.user, m.rs.room)
	}
	if m, cmd := update(t, m, "down", "enter"); cmd == nil || m.rs.popup != ropNone || !m.inThread {
		t.Error("not sent from the thread")
	}
}
