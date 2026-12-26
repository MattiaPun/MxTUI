package ui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"git.punjwani.pm/Mattia/MxTUI/internal/config"
	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
	"github.com/charmbracelet/x/ansi"
)

// run executes a command with everything it batches or sequences.
func run(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	msg := cmd()
	if v := reflect.ValueOf(msg); v.Kind() == reflect.Slice {
		for i := range v.Len() {
			if c, ok := v.Index(i).Interface().(tea.Cmd); ok {
				run(c)
			}
		}
	}
}

func fakeNotifySend(t *testing.T) (read func() string) {
	t.Helper()
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		t.Skip("fakes notify-send")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	script := "#!/bin/sh\nfor a in \"$@\"; do case $a in --*) ;; *) printf '%s|' \"$a\" ;; esac; done >> " + out + "; echo >> " + out + "\n"
	if err := os.WriteFile(filepath.Join(dir, "notify-send"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	return func() string {
		data, _ := os.ReadFile(out)
		_ = os.Remove(out)
		return string(data)
	}
}

func TestNotices(t *testing.T) {
	read := fakeNotifySend(t)
	m := roomWithTimeline(t, bobMsg)
	config.AppConfig.App.TerminalBell = false
	notice := func(room, body, html string) matrix.Notice {
		return matrix.Notice{RoomID: room, RoomName: "bees", Msg: matrix.Message{SenderName: "Bob", Body: body, HTML: html}}
	}

	run(m.noticeCmd([]matrix.Notice{notice("!a", "seen", ""), notice("!b", "a <b> & c\nd", "")}))
	if got := read(); got != "bees|<b>Bob</b>\na &lt;b&gt; &amp; c d|\n" {
		t.Errorf("focused: %q", got)
	}
	m = feed(m, tea.BlurMsg{})
	run(m.noticeCmd([]matrix.Notice{notice("!a", "-x", "")}))
	if got := read(); got != "bees|<b>Bob</b>\n-x|\n" {
		t.Errorf("open room of an unfocused terminal: %q", got)
	}
	run(m.noticeCmd([]matrix.Notice{notice("!b", "it is Snape", "it is <span data-mx-spoiler>Snape</span>")}))
	if got := read(); strings.Contains(got, "Snape") || got == "" {
		t.Errorf("spoiler: %q", got)
	}
	var many []matrix.Notice
	for range 7 {
		many = append(many, notice("!b", "x", ""))
	}
	run(m.noticeCmd(many))
	if got := read(); strings.Count(got, "bees|") != 3 || !strings.HasSuffix(got, "MxTUI|4 more messages|\n") {
		t.Errorf("many: %q", got)
	}
	m, _ = update(t, m, "N")
	if run(m.noticeCmd(many)); read() != "" || m.status == "" {
		t.Error("N did not silence")
	}
	if m, _ = update(t, m, "N"); m.quiet {
		t.Error("second N keeps it silent")
	}
}

func TestFocusReports(t *testing.T) {
	m := roomWithTimeline(t, bobMsg)
	if m = feed(m, tea.BlurMsg{}); !m.blurred || m.markRead() != nil {
		t.Error("marks as read without the focus")
	}
	if m = feed(m, tea.FocusMsg{}); m.blurred {
		t.Error("still blurred")
	}
}

func TestNextRoom(t *testing.T) {
	m := feed(testModel(t), matrix.UpdateMsg{Rooms: []matrix.Room{
		{ID: "!s", Name: "Space", Space: true},
		{ID: "!a", Name: "a", Spaces: []string{"!s"}, Unread: 1},
		{ID: "!b", Name: "b", Spaces: []string{"!s"}},
		{ID: "!c", Name: "c", Unread: 2},
		{ID: "!d", Name: "d", Unread: 1, Highlight: 1},
		{ID: "!i", Name: "i", Invite: true, Unread: 1},
	}})
	m.selectSpace("!s")
	ctrl := func(k tea.Key) {
		next, _ := m.Update(tea.KeyPressMsg(k))
		m = next.(model)
	}
	for _, want := range []string{"!a", "!c", "!d", "!a"} {
		if ctrl(tea.Key{Code: 'a', Mod: tea.ModCtrl}); m.openRoom != want {
			t.Fatalf("opened %s, want %s", m.openRoom, want)
		}
		if m.roomList()[m.cursorRooms].ID != want {
			t.Error("cursor not on the room")
		}
	}
	if m.rs.space != "" {
		t.Error("room outside the space, but the space stayed selected")
	}
	if ctrl(tea.Key{Code: 'h', Mod: tea.ModCtrl}); m.openRoom != "!d" {
		t.Errorf("mention: opened %s", m.openRoom)
	}
	if ctrl(tea.Key{Code: 'h', Mod: tea.ModCtrl}); m.openRoom != "!d" || m.status != "no mentions" {
		t.Errorf("no other mention: %s %q", m.openRoom, m.status)
	}

	// Some terminals send ctrl+h for backspace: it must delete in inputs
	m.focus = focusRooms
	m, _ = update(t, m, "/", "x", "y")
	if ctrl(tea.Key{Code: 'h', Mod: tea.ModCtrl}); m.filter.Value() != "x" || m.openRoom != "!d" {
		t.Errorf("filter=%q", m.filter.Value())
	}
}

func TestNotifyPopup(t *testing.T) {
	m := feed(testModel(t), matrix.UpdateMsg{Rooms: []matrix.Room{{ID: "!a", Name: "a", Notify: matrix.NotifyMentions}}})
	m, _ = update(t, m, "n")
	if m.rs.popup != ropNotify || notifyLevels[m.rs.idx] != matrix.NotifyMentions {
		t.Fatalf("popup=%d idx=%d", m.rs.popup, m.rs.idx)
	}
	m, _ = update(t, m, "k", "k", "k")
	m, cmd := update(t, m, "enter")
	if m.rs.idx != 0 || cmd == nil || !m.rs.busy {
		t.Error("enter should set the default")
	}
	if m = feed(m, roomResultMsg{from: m.rs.opened, status: "ok"}); m.rs.popup != ropNone {
		t.Error("popup stays open")
	}
}

func TestSearchModes(t *testing.T) {
	m := feed(testModel(t), matrix.UpdateMsg{Rooms: []matrix.Room{{ID: "!a", Name: "alpha"}, {ID: "!b", Name: "beta"}}})
	ctrl := func(k tea.Key) tea.Cmd {
		next, cmd := m.Update(tea.KeyPressMsg(k))
		m = next.(model)
		return cmd
	}
	m, _ = update(t, m, "/", "b")
	if len(m.roomList()) != 1 {
		t.Fatal("rooms are not filtered")
	}
	ctrl(tea.Key{Code: 'b', Mod: tea.ModCtrl})
	if m.search.mode != searchDirectory {
		t.Fatalf("mode=%d", m.search.mode)
	}
	ctrl(tea.Key{Code: 'n', Mod: tea.ModCtrl})
	ctrl(tea.Key{Code: 'n', Mod: tea.ModCtrl})
	if m.search.mode != searchMessages || len(m.roomList()) != 2 {
		t.Fatalf("mode=%d rooms=%d", m.search.mode, len(m.roomList()))
	}
	if cmd := ctrl(tea.Key{Code: tea.KeyEnter}); cmd == nil || !m.search.loading {
		t.Fatal("enter should search")
	}
	if cmd := ctrl(tea.Key{Code: tea.KeyEnter}); cmd != nil {
		t.Error("the same search runs twice")
	}
	hits := searchResults{hits: []matrix.Hit{
		{RoomID: "!a", RoomName: "alpha", Msg: matrix.Message{ID: "$1", SenderName: "Bob", Body: "hi"}},
		{RoomID: "!b", RoomName: "beta", Msg: matrix.Message{ID: "$2", SenderName: "Eve", Body: "bye"}},
	}}
	m = feed(m, searchMsg{mode: searchMessages, query: "old", searchResults: hits})
	m = feed(m, searchMsg{mode: searchPeople, query: "b", searchResults: hits})
	if m.search.count() != 0 {
		t.Fatal("results of an older search")
	}
	m = feed(m, searchMsg{mode: searchMessages, query: "b", searchResults: hits, err: errTest})
	if view := ansi.Strip(m.render()); !strings.Contains(view, "alpha · Bob") || !strings.Contains(view, "  hi ") || !strings.Contains(view, "boom") {
		t.Error("hits or the error do not show")
	}

	ctrl(tea.Key{Code: tea.KeyDown})
	ctrl(tea.Key{Code: tea.KeyDown})
	ctrl(tea.Key{Code: tea.KeyEnter})
	if m.openRoom != "!b" || m.jump.event != "$2" || m.filtering {
		t.Fatalf("open=%s jump=%+v", m.openRoom, m.jump)
	}

	// The results are still there, esc drops them
	m.focus = focusRooms
	if m, _ = update(t, m, "/"); m.search.count() != 2 || m.jump.event != "" {
		t.Error("results lost, or the jump goes on")
	}
	if m, _ = update(t, m, "esc"); m.search.mode != searchRooms || m.filter.Value() != "" || m.filtering {
		t.Error("esc should end the search")
	}
}

func TestTypedUser(t *testing.T) {
	bob := []matrix.Member{{ID: "@bob:x", Name: "Bob"}}
	if got := addTypedUser(bob, "@eve:y"); len(got) != 2 || got[0].ID != "@eve:y" {
		t.Errorf("%v", got)
	}
	if len(addTypedUser(bob, "@bob:x")) != 1 || len(addTypedUser(bob, "bob")) != 1 {
		t.Error("added a known or partial user")
	}
}

func TestJump(t *testing.T) {
	m := roomWithTimeline(t, bobMsg, myMsg)
	m.jump = jumpState{room: "!a", event: "$1"}
	m.status = jumpStatus
	if m.continueJump(); m.cursorMsg != "$1" || m.jump.event != "" || m.status != "" {
		t.Errorf("cursor=%q jump=%+v status=%q", m.cursorMsg, m.jump, m.status)
	}

	m.jump = jumpState{room: "!a", event: "$old"}
	for i := range jumpPages {
		if m.paginating = false; m.continueJump() == nil {
			t.Fatalf("gave up at page %d", i)
		}
	}
	if m.paginating = false; m.continueJump() != nil || m.jump.event != "" || m.status == "" {
		t.Error("no end to the pages")
	}

	m.jump = jumpState{room: "!a", event: "$old"}
	m = feed(m, paginateResultMsg{roomID: "!a", err: errTest})
	if m.jump.event != "" || !strings.Contains(m.status, "boom") {
		t.Errorf("after an error: %+v %q", m.jump, m.status)
	}
	m.jump = jumpState{room: "!gone", event: "$old"}
	if m.continueJump(); m.jump.event != "" {
		t.Error("jump goes on in another room")
	}

	// History of the room before this one failed
	clear(m.atStart)
	m.jump, m.status = jumpState{room: "!a", event: "$old"}, jumpStatus
	m = feed(m, paginateResultMsg{roomID: "!b", err: errTest})
	if m.jump.event == "" || m.status != jumpStatus || m.atStart["!a"] {
		t.Errorf("another room ended the jump: %+v %q", m.jump, m.status)
	}
	if m = click(t, m, tea.MouseWheelUp, 60, 10); m.jump.event != "" || m.status != "" {
		t.Error("the wheel should end the jump")
	}
}

func TestHelpShowsEveryKeybind(t *testing.T) {
	m := testModel(t)
	config.AppConfig.Keybinds.Other.Logout = nil
	lines, _ := m.helpLines()
	text := ansi.Strip(strings.Join(lines, "\n"))
	kb := reflect.TypeOf(config.AppConfig.Keybinds)
	count := 0
	for i := range kb.NumField() {
		for j := range kb.Field(i).Type.NumField() {
			tag := strings.ReplaceAll(kb.Field(i).Type.Field(j).Tag.Get("toml"), "_", " ")
			count++
			if !strings.Contains(text, tag[1:]) {
				t.Errorf("help lacks %q", tag)
			}
		}
	}
	if count < 40 || !strings.Contains(text, "not set") {
		t.Errorf("%d keybinds", count)
	}
}

func TestNewViewsFit(t *testing.T) {
	long := strings.Repeat("long 日本 ", 30)
	var hits []matrix.Hit
	for range 40 {
		hits = append(hits, matrix.Hit{RoomName: long, Msg: matrix.Message{SenderName: long, Body: long}})
	}
	for _, size := range [][2]int{{minWidth, minHeight}, {90, 30}, {200, 60}} {
		base := feed(testModel(t), matrix.UpdateMsg{Rooms: []matrix.Room{{ID: "!r", Name: long, IsDirect: true, Presence: "online", Unread: 3}}})
		base = feed(base, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		check := func(name string, m model, want ...string) {
			t.Helper()
			lines := strings.Split(m.render(), "\n")
			if len(lines) > size[1] {
				t.Errorf("%s at %v: %d lines", name, size, len(lines))
			}
			for _, l := range lines {
				if w := ansi.StringWidth(l); w > size[0] {
					t.Errorf("%s at %v: %d cells wide", name, size, w)
					break
				}
			}
			for _, w := range want {
				if !strings.Contains(ansi.Strip(m.render()), w) {
					t.Errorf("%s at %v lacks %q", name, size, w)
				}
			}
		}
		check("list", base, "● long")
		notify, _ := update(t, base, "n")
		check("notify", notify, "mentions only", "[enter] Set")
		help, _ := update(t, base, "?")
		check("help", help, "Keybinds", "Close", "Cycle focus next")
		help, _ = update(t, help, "G")
		check("help end", help, "Logout")
		m, _ := update(t, base, "/", long)
		m.search = searchState{mode: searchMessages, query: "x", err: long, idx: 39, searchResults: searchResults{hits: hits}}
		check("search", m, "< Messages >", "  long")
		m.search = searchState{mode: searchDirectory, query: "x", searchResults: searchResults{rooms: []matrix.PublicRoom{{Name: long, Topic: long}}}}
		check("directory", m, "0 members")
		m.search = searchState{mode: searchPeople}
		check("people", m, "enter")
	}
}

func TestExternalEditor(t *testing.T) {
	m := roomWithTimeline(t, bobMsg)
	m, _ = update(t, m, "i", "draft")
	m = feed(m, editorMsg{room: "!a", err: errTest})
	if m.composer.Value() != "draft" || !strings.Contains(m.status, "boom") {
		t.Errorf("failed editor: %q %q", m.composer.Value(), m.status)
	}
	m = feed(m, editorMsg{room: "!a", text: "one\r\ntwo\n"})
	if m.composer.Value() != "one\ntwo" || m.composer.Height() != 2 {
		t.Errorf("text=%q", m.composer.Value())
	}
	m = feed(m, editorMsg{room: "!other", text: "secret"})
	if m.composer.Value() != "one\ntwo" {
		t.Error("text of another room")
	}

	t.Setenv("TMPDIR", t.TempDir())
	if cmd, err := editorCmd("!a", "x"); err != nil || cmd == nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(os.Getenv("TMPDIR"), "mxtui-*"))
	if info, err := os.Stat(files[0]); err != nil || info.Mode().Perm() != 0600 {
		t.Errorf("%v %v", info, err)
	}
}

func TestMarkedRoom(t *testing.T) {
	m := feed(testModel(t), matrix.UpdateMsg{Rooms: []matrix.Room{
		{ID: "!s", Name: "Space", Space: true}, {ID: "!a", Name: "a"}, {ID: "!b", Name: "bees", Marked: true, Spaces: []string{"!s"}},
	}})
	view := ansi.Strip(m.render())
	for _, want := range []string{"1 unread", "S•"} {
		if !strings.Contains(view, want) {
			t.Errorf("view lacks %q", want)
		}
	}
	if line := ansi.Strip(m.roomLine(m.rooms[2], 5, 20)); !strings.HasSuffix(line, "•") {
		t.Errorf("room line %q", line)
	}
	if m.nextRoom("unread rooms", matrix.Room.HasUnread); m.openRoom != "!b" {
		t.Errorf("next unread opened %q", m.openRoom)
	}
	if _, cmd := update(t, m, "U"); cmd == nil {
		t.Error("U does nothing")
	}
}

// Opening a marked room takes the mark away, also when all of it is read.
func TestOpenClearsMark(t *testing.T) {
	var saved []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/rooms/!a/account_data/m.marked_unread") {
			body, _ := io.ReadAll(r.Body)
			saved = append(saved, string(body))
		}
		_, _ = io.WriteString(w, `{}`)
	}))
	defer srv.Close()
	m := testModel(t)
	acc := config.AppCredentials.Account
	acc.Homeserver = srv.URL
	if err := m.startClient(acc); err != nil {
		t.Fatal(err)
	}
	m.atStart["!a"] = true
	run(m.showRoom(matrix.Room{ID: "!a"}))
	if len(saved) != 0 {
		t.Errorf("not marked, but saved %v", saved)
	}
	run(m.showRoom(matrix.Room{ID: "!a", Marked: true}))
	if len(saved) != 1 || saved[0] != `{"unread":false}` {
		t.Errorf("saved %v", saved)
	}
}

func TestClickNotification(t *testing.T) {
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		t.Skip("fakes notify-send")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notify-send"), []byte("#!/bin/sh\necho 7\necho default\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)

	m := feed(roomWithTimeline(t, bobMsg), matrix.UpdateMsg{Rooms: []matrix.Room{
		{ID: "!a", Name: "a"}, {ID: "!b", Name: "b"}, {ID: "!i", Name: "i", Invite: true},
	}})
	clicked := make(chan tea.Msg, 1)
	m.send = func(msg tea.Msg) { clicked <- msg }
	click := func(n matrix.Notice) {
		t.Helper()
		run(m.noticeCmd([]matrix.Notice{n}))
		select {
		case msg := <-clicked:
			m = feed(m, msg)
		case <-time.After(5 * time.Second):
			t.Fatal("no click")
		}
	}

	m.confirmDelete = bobMsg.ID
	click(matrix.Notice{RoomID: "!b", Msg: matrix.Message{ThreadRoot: "$root"}})
	if m.openRoom != "!b" || m.threadRoot != "$root" || !m.inThread || m.confirmDelete != "" {
		t.Errorf("room=%s thread=%q delete=%q", m.openRoom, m.threadRoot, m.confirmDelete)
	}
	click(matrix.Notice{RoomID: "!i"})
	if m.rs.popup != ropInvite || m.rs.room != "!i" {
		t.Errorf("invite: popup=%d room=%s", m.rs.popup, m.rs.room)
	}
}

func TestSearchFromEverywhere(t *testing.T) {
	base := roomWithTimeline(t, bobMsg)
	for _, focus := range []int{focusRail, focusRooms, focusTimeline} {
		m := base
		m.focus = focus
		if m, _ = update(t, m, "/", "x"); !m.filtering || m.focus != focusRooms || m.filter.Value() != "x" {
			t.Errorf("focus %d: filtering=%v text=%q", focus, m.filtering, m.filter.Value())
		}
	}
	base.rooms = []matrix.Room{{ID: "!a", Name: "a"}, {ID: "!x", Name: "x"}}
	if m, _ := update(t, base, "/", "x", "esc"); m.filtering || m.roomList()[m.cursorRooms].ID != "!x" {
		t.Errorf("esc: filtering=%v cursor=%d", m.filtering, m.cursorRooms)
	}
	m, _ := update(t, base, "i", "/")
	if m.filtering || m.composer.Value() != "/" {
		t.Errorf("composer: filtering=%v text=%q", m.filtering, m.composer.Value())
	}
}
