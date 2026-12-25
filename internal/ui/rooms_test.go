package ui

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
	"github.com/charmbracelet/x/ansi"
)

func feed(m model, msg tea.Msg) model {
	next, _ := m.Update(msg)
	return next.(model)
}

func spaceModel(t *testing.T) model {
	t.Helper()
	return feed(testModel(t), matrix.UpdateMsg{Mode: matrix.ModeSliding, Rooms: []matrix.Room{
		{ID: "!inv", Name: "party", Invite: true, Inviter: "@bob:example.org"},
		{ID: "!low", Name: "logs", LowPriority: true},
		{ID: "!dev", Name: "dev", Spaces: []string{"!work"}, Unread: 2},
		{ID: "!work", Name: "Work", Space: true},
		{ID: "!bob", Name: "bob", IsDirect: true},
		{ID: "!fav", Name: "news", Favourite: true},
	}})
}

func ids(rooms []matrix.Room) string {
	var out []string
	for _, r := range rooms {
		out = append(out, r.ID)
	}
	return strings.Join(out, " ")
}

func TestSectionsAndSpaces(t *testing.T) {
	m := spaceModel(t)
	if got := ids(m.roomList()); got != "!inv !fav !bob !dev !low" {
		t.Fatalf("home: %s", got)
	}
	view := ansi.Strip(m.render())
	for _, want := range []string{"INVITES", "FAVOURITES", "DIRECT", "ROOMS", "LOW PRIORITY", "W•"} {
		if !strings.Contains(view, want) {
			t.Errorf("view lacks %q", want)
		}
	}

	m, _ = press(t, m, "]")
	if got := ids(m.roomList()); m.rs.space != "!work" || got != "!dev" {
		t.Fatalf("space %q shows %s", m.rs.space, got)
	}
	if strings.Contains(ansi.Strip(m.render()), "DIRECT") {
		t.Error("a single section needs no header")
	}

	// Leaving the space elsewhere goes back Home
	m = feed(m, matrix.UpdateMsg{Rooms: []matrix.Room{{ID: "!dev", Name: "dev"}}, Mode: matrix.ModeSliding})
	if m.rs.space != "" || len(m.roomList()) != 1 {
		t.Errorf("space=%q rooms=%d", m.rs.space, len(m.roomList()))
	}
}

// The cursor line stays visible although headers take lines too.
func TestRoomListScrollsWithHeaders(t *testing.T) {
	m := testModel(t)
	var rooms []matrix.Room
	for i := range 60 {
		rooms = append(rooms, matrix.Room{ID: string(rune('A' + i)), Name: "r" + string(rune('A'+i)), IsDirect: i%2 == 0})
	}
	m = feed(m, matrix.UpdateMsg{Rooms: rooms, Mode: matrix.ModeSliding})
	for _, keys := range [][]string{{"G"}, {"g", "g"}} {
		m, _ = press(t, m, keys...)
		rows := roomRows(m.roomList())
		pos := slices.Index(rows, m.cursorRooms)
		if pos < m.roomsOffset || pos >= m.roomsOffset+m.roomListHeight() {
			t.Errorf("%v: line %d not in view from %d", keys, pos, m.roomsOffset)
		}
	}
	if m.roomsOffset != 0 {
		t.Errorf("top header hidden: offset=%d", m.roomsOffset)
	}
}

func TestInvitePopupAndOpenAfterJoin(t *testing.T) {
	m := spaceModel(t)
	m, _ = press(t, m, "enter")
	if m.rs.popup != ropInvite || m.openRoom != "" {
		t.Fatalf("popup=%d open=%q", m.rs.popup, m.openRoom)
	}
	m, cmd := press(t, m, "y")
	if cmd == nil || !m.rs.busy {
		t.Fatal("y should join")
	}

	// A failed join keeps the popup with the error
	failed := feed(m, roomResultMsg{from: m.rs.opened, err: errTest})
	if failed.rs.popup != ropInvite || failed.rs.busy || failed.rs.err != "boom" {
		t.Errorf("after an error: %+v", failed.rs)
	}

	// The room opens once sync shows it as joined, not before
	m = feed(m, roomResultMsg{from: m.rs.opened, open: "!inv", status: "joined"})
	if m.rs.popup != ropNone || m.openRoom != "" {
		t.Fatalf("popup=%d open=%q", m.rs.popup, m.openRoom)
	}
	m = feed(m, matrix.UpdateMsg{Rooms: []matrix.Room{{ID: "!inv", Name: "party"}}, Mode: matrix.ModeSliding})
	if m.openRoom != "!inv" || m.focus != focusTimeline {
		t.Errorf("open=%q focus=%d", m.openRoom, m.focus)
	}
}

func TestDirectoryIgnoresOldSearch(t *testing.T) {
	m := spaceModel(t)
	m, _ = press(t, m, "J", "g", "o", "enter")
	if m.rs.searched != "go" || !m.rs.loading {
		t.Fatalf("searched=%q loading=%v", m.rs.searched, m.rs.loading)
	}
	m = feed(m, directoryMsg{query: "", rooms: []matrix.PublicRoom{{ID: "!old", Name: "old"}}})
	if len(m.rs.results) != 0 {
		t.Error("results of an older search shown")
	}
	m = feed(m, directoryMsg{query: "go", rooms: []matrix.PublicRoom{{ID: "!go", Name: "go\x1b[2Jlang"}}})
	if view := m.roomPopup(); !strings.Contains(view, "go[2Jlang") {
		t.Error("result missing, or its escape sequence was kept")
	}
	m, cmd := press(t, m, "enter")
	if cmd == nil || !m.rs.busy {
		t.Error("enter on a result should join it")
	}
}

func TestCreateFormRows(t *testing.T) {
	m := spaceModel(t)
	m, _ = press(t, m, "C", "enter")
	if m.rs.err == "" || m.rs.busy {
		t.Fatal("a room needs a name")
	}
	m, _ = press(t, m, "x")
	for range 3 { // Name, topic, space, public
		m = feed(m, tea.KeyPressMsg{Code: tea.KeyTab})
	}
	m = feed(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if !m.rs.create.Public || m.rs.create.Encrypted || !slices.Contains(m.rs.createRows(), rowAlias) {
		t.Errorf("public: %+v rows=%v", m.rs.create, m.rs.createRows())
	}
}

func TestMemberActionsFollowPower(t *testing.T) {
	m := spaceModel(t)
	m.rs.info = &infoState{room: "!dev"}
	m = feed(m, roomInfoMsg{room: "!dev", info: matrix.RoomInfo{MyPower: 50, CanKick: true, CanBan: true, Members: []matrix.Member{
		{ID: "@boss:x", Name: "boss", Membership: "join", Power: 100},
		{ID: "@bob:x", Name: "bob", Membership: "join"},
	}}})
	if m, _ = press(t, m, "x"); m.rs.popup != ropNone {
		t.Error("cannot remove someone with more power")
	}
	if view := ansi.Strip(m.render()); !strings.Contains(view, "admin") || strings.Contains(view, "[x] Remove") {
		t.Error("info view shows wrong role or keys")
	}
	if m, _ = press(t, m, "j", "x"); m.rs.popup != ropPrompt || m.rs.user != "@bob:x" {
		t.Errorf("popup=%d user=%q", m.rs.popup, m.rs.user)
	}
}

// Spaces that contain each other must not hide one another, and a subspace
// stays selected through the next sync.
func TestNestedSpaces(t *testing.T) {
	update := matrix.UpdateMsg{Mode: matrix.ModeSliding, Rooms: []matrix.Room{
		{ID: "!a", Name: "A", Space: true, Spaces: []string{"!b"}},
		{ID: "!b", Name: "B", Space: true, Spaces: []string{"!a"}},
		{ID: "!sub", Name: "Sub", Space: true, Spaces: []string{"!a", "!b"}},
		{ID: "!r", Name: "r", Spaces: []string{"!sub", "!a", "!b"}},
	}}
	m := feed(testModel(t), update)
	if got := ids(m.spaces()); got != "!a !b" {
		t.Fatalf("rail: %s", got)
	}
	m.rs.openNext = "!sub"
	m = feed(feed(m, update), update)
	if got := ids(m.spaces()); m.rs.space != "!sub" || got != "!a !b !sub" || ids(m.roomList()) != "!r" {
		t.Errorf("space=%q rail=%s", m.rs.space, got)
	}
	if m, _ = press(t, m, "["); m.rs.space != "!b" || len(m.spaces()) != 2 {
		t.Errorf("after leaving the subspace: space=%q", m.rs.space)
	}
}

// A room created in a space arrives in sync before its link to the space.
func TestNewRoomKeepsSpace(t *testing.T) {
	m := spaceModel(t)
	m, _ = press(t, m, "]")
	m.rs.openNext = "!new"
	m = feed(m, matrix.UpdateMsg{Mode: matrix.ModeSliding, Rooms: append([]matrix.Room{{ID: "!new", Name: "new"}}, m.rooms...)})
	if m.openRoom != "!new" || m.rs.space != "!work" {
		t.Errorf("open=%q space=%q", m.openRoom, m.rs.space)
	}
}

func TestDirectoryOtherSpaceAndRetry(t *testing.T) {
	m := spaceModel(t)
	m, _ = press(t, m, "]", "J")
	m = feed(m, directoryMsg{space: "", rooms: []matrix.PublicRoom{{ID: "!x", Name: "x"}}})
	if len(m.rs.results) != 0 {
		t.Error("results of Home shown for the space")
	}
	m = feed(m, directoryMsg{space: "!work", err: errTest})
	if m.rs.err != "boom" {
		t.Fatal("error not shown")
	}
	if m, cmd := press(t, m, "enter"); cmd == nil || !m.rs.loading || m.rs.err != "" {
		t.Error("enter should try again after an error")
	}
}

// Every popup and the info view fit the smallest supported terminal.
func TestRoomViewsFitSmallTerminal(t *testing.T) {
	long := strings.Repeat("long 日本 ", 30)
	rooms := []matrix.Room{{ID: "!r", Name: long, Topic: long, Alias: "#" + long}, {ID: "!i", Name: long, Invite: true, Inviter: "@" + long}}
	var members []matrix.Member
	for i := range 50 {
		members = append(members, matrix.Member{ID: "@u" + string(rune('A'+i)) + ":x", Name: long, Membership: "join"})
	}
	for _, size := range [][2]int{{minWidth, minHeight}, {90, 30}, {200, 60}} {
		base := feed(testModel(t), matrix.UpdateMsg{Mode: matrix.ModeSliding, Rooms: rooms})
		base = feed(base, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		check := func(name string, m model) {
			t.Helper()
			lines := strings.Split(m.render(), "\n")
			if len(lines) > size[1] {
				t.Errorf("%s at %v: %d lines", name, size, len(lines))
			}
			for _, l := range lines {
				if w := ansi.StringWidth(l); w > size[0] {
					t.Errorf("%s at %v: %d cells wide: %q", name, size, w, ansi.Strip(l))
					break
				}
			}
			if popup := m.roomPopup(); popup != "" && lipgloss.Width(popup) > size[0] {
				t.Errorf("%s at %v: popup %d cells wide", name, size, lipgloss.Width(popup))
			}
		}
		check("list", base)
		invite, _ := press(t, base, "enter")
		check("invite", invite)
		joined, _ := press(t, base, "j")
		for _, key := range []string{"L", "J", "C", "D"} {
			m, _ := press(t, joined, key)
			m.rs.err = long
			check(key, m)
			if key == "J" {
				m = feed(m, directoryMsg{rooms: []matrix.PublicRoom{{ID: "!p", Name: long, Topic: long, Space: true}}})
				check("results", m)
			}
		}
		info, _ := press(t, joined, "I")
		check("info loading", info)
		info = feed(info, roomInfoMsg{room: "!r", info: matrix.RoomInfo{Members: members, MyPower: 100, CanInvite: true, CanKick: true, CanBan: true, CanName: true, CanTopic: true, CanRole: true}})
		info, _ = press(t, info, "G")
		check("info", info)
		if view := ansi.Strip(info.render()); !strings.Contains(view, "[b] Ban") || !strings.Contains(view, "> ") {
			t.Errorf("info at %v lacks the last key or the cursor", size)
		}
	}
}

// A slash command, or a popup closed with esc, may end while another popup
// waits for its own action.
func TestLateRoomResult(t *testing.T) {
	m := spaceModel(t)
	m, _ = press(t, m, "enter", "y")
	old := m.rs.opened
	m, _ = press(t, m, "esc", "enter", "y")
	if m.rs.popup != ropInvite || !m.rs.busy {
		t.Fatalf("%+v", m.rs)
	}
	for _, msg := range []roomResultMsg{{status: "invited"}, {err: errTest}, {from: old, err: errTest}} {
		if m = feed(m, msg); m.rs.popup != ropInvite || !m.rs.busy || m.rs.err != "" || m.status == "" {
			t.Errorf("%+v changed the popup: %+v", msg, m.rs)
		}
	}
	if m = feed(m, roomResultMsg{from: m.rs.opened, status: "joined"}); m.rs.popup != ropNone {
		t.Error("popup stays open")
	}
}

func TestNewRoomWaitsForQuestion(t *testing.T) {
	m := roomWithTimeline(t, bobMsg, myMsg)
	m, _ = press(t, m, "k", "d")
	if view := ansi.Strip(m.render()); !strings.Contains(view, "Bob: hi") {
		t.Error("the popup does not say which message")
	}
	m.rs.openNext = "!b"
	if m.openWhenSynced(); m.openRoom != "!a" || m.confirmDelete != "$1" {
		t.Errorf("open=%q while asking to delete %q", m.openRoom, m.confirmDelete)
	}
	m = feed(m, matrix.UpdateMsg{Rooms: []matrix.Room{{ID: "!b", Name: "bees"}}})
	if m.openRoom != "" || m.confirmDelete != "" {
		t.Error("the question outlives its room")
	}
}

func TestIgnoreFromUI(t *testing.T) {
	m := spaceModel(t)
	m.rs.info = &infoState{room: "!dev"}
	m = feed(m, roomInfoMsg{room: "!dev", info: matrix.RoomInfo{Members: []matrix.Member{
		{ID: "@me:example.org", Name: "me", Membership: "join"},
		{ID: "@bob:x", Name: "bob", Membership: "join", Ignored: true},
		{ID: "@eve:x", Name: "eve", Membership: "join"},
	}}})
	if _, cmd := press(t, m, "g"); cmd != nil || strings.Contains(ansi.Strip(m.render()), "[g]") {
		t.Error("offers to ignore ourselves")
	}
	m, _ = press(t, m, "j")
	if view := ansi.Strip(m.render()); !strings.Contains(view, "[g] Unignore") || !strings.Contains(view, "ignored") {
		t.Errorf("ignored member:\n%s", view)
	}
	m, _ = press(t, m, "j")
	if _, cmd := press(t, m, "g"); cmd == nil || !strings.Contains(ansi.Strip(m.render()), "[g] Ignore") {
		t.Error("cannot ignore a member")
	}

	m = roomWithTimeline(t, bobMsg)
	m, _ = update(t, m, "i", "/ignore", "enter")
	if m.status != "you ignore nobody" || m.composer.Value() != "" {
		t.Errorf("status %q, composer %q", m.status, m.composer.Value())
	}
	if _, cmd := update(t, m, "/ignore @bob:example.org", "enter"); cmd == nil {
		t.Error("/ignore does nothing")
	}
}

func TestReportAndDeleteWithReason(t *testing.T) {
	m := roomWithTimeline(t, bobMsg, myMsg)
	m, _ = update(t, m, "!")
	if m.rs.popup != ropNone || m.status == "" {
		t.Error("reports an own message")
	}
	m, _ = update(t, m, "k", "!")
	if m.rs.popup != ropPrompt || m.rs.prompt != promptReport || m.rs.user != "$1" {
		t.Fatalf("report: %+v", m.rs)
	}
	if m, cmd := update(t, m, "enter"); cmd == nil || !m.rs.busy { // The reason is optional
		t.Error("report not sent")
	}
	m, _ = update(t, m, "esc", "d", "r")
	if m.confirmDelete != "" || m.rs.prompt != promptDelete || m.rs.user != "$1" {
		t.Fatalf("delete: %q %+v", m.confirmDelete, m.rs)
	}
	if m, cmd := update(t, m, "spam", "enter"); cmd == nil || !m.rs.busy {
		t.Error("delete not sent")
	}
}
