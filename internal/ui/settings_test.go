package ui

import (
	"testing"

	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
)

func TestRoomSettings(t *testing.T) {
	m := feed(testModel(t), matrix.UpdateMsg{Rooms: []matrix.Room{{ID: "!r", Name: "Bob, Carol", Topic: "old"}}})
	m, _ = press(t, m, "I")
	members := []matrix.Member{
		{ID: "@me:example.org", Name: "me", Membership: "join", Power: 60},
		{ID: "@mod:x", Name: "mod", Membership: "join", Power: 60},
		{ID: "@bob:x", Name: "bob", Membership: "join"},
	}
	plain := feed(m, roomInfoMsg{room: "!r", info: matrix.RoomInfo{Members: members, MyPower: 60}})
	for _, k := range []string{"r", "t", "p"} {
		if next, _ := press(t, plain, "G", k); next.rs.popup != ropNone {
			t.Errorf("%s works without the power for it", k)
		}
	}

	m = feed(m, roomInfoMsg{room: "!r", info: matrix.RoomInfo{Members: members, MyPower: 60, CanName: true, CanTopic: true, CanRole: true}})
	shows(t, "info", m, "[r] Name", "[t] Topic")
	name, _ := press(t, m, "r")
	if v := name.rs.input.Value(); v != "" {
		t.Errorf("name %q: it is made from the members", v)
	}
	if name, _ = press(t, name, "enter"); name.rs.err == "" || name.rs.busy {
		t.Error("took an empty name")
	}
	if name, cmd := press(t, name, "x", "enter"); !name.rs.busy || cmd == nil {
		t.Error("name not sent")
	}
	if topic, _ := press(t, m, "t"); topic.rs.input.Value() != "old" {
		t.Errorf("topic %q", topic.rs.input.Value())
	}

	for _, keys := range [][]string{{"p"}, {"j", "p"}} { // Ourselves, and someone of our level
		if next, _ := press(t, m, keys...); next.rs.popup != ropNone {
			t.Errorf("%v offers a role", keys)
		}
	}
	role, _ := press(t, m, "G", "p")
	if role.rs.popup != ropRole || role.rs.user != "@bob:x" || len(role.rs.roles) != 2 {
		t.Fatalf("popup=%d user=%s roles=%v: want member and moderator", role.rs.popup, role.rs.user, role.rs.roles)
	}
	if role, cmd := press(t, role, "j", "enter"); !role.rs.busy || cmd == nil || role.rs.idx != 1 {
		t.Error("role not sent")
	}
}
