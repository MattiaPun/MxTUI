package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/MattiaPun/MxTUI/internal/config"
	"github.com/MattiaPun/MxTUI/internal/matrix"
)

func testModel(t *testing.T) model {
	t.Helper()
	if err := config.LoadConfig(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	InitStyles(true)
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
		next, cmd = m.Update(key(k))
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

func key(k string) tea.KeyPressMsg {
	switch k {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	case "backspace":
		return tea.KeyPressMsg{Code: tea.KeyBackspace}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "ctrl+z":
		return tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEsc}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "shift+tab":
		return tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	}
	return tea.KeyPressMsg{Code: []rune(k)[0], Text: k}
}

// roomWithTimeline opens a room whose timeline holds msgs.
func roomWithTimeline(t *testing.T, msgs ...matrix.Message) model {
	t.Helper()
	m := testModel(t)
	next, _ := m.Update(matrix.UpdateMsg{Rooms: []matrix.Room{{ID: "!a", Name: "a", Alias: "#a:example.org"}, {ID: "!b", Name: "bees"}}})
	m, _ = press(t, next.(model), "enter")
	m.timeline = msgs
	m.paginating = false
	return m
}

func update(t *testing.T, m model, keys ...string) (model, tea.Cmd) {
	t.Helper()
	var cmd tea.Cmd
	for _, k := range keys {
		var next tea.Model
		next, cmd = m.Update(key(k))
		m = next.(model)
	}
	return m, cmd
}

var (
	bobMsg = matrix.Message{ID: "$1", Sender: "@bob:example.org", SenderName: "Bob", Body: "hi"}
	myMsg  = matrix.Message{ID: "$2", Sender: "@me:example.org", SenderName: "Me", Body: "hello"}
)

func TestComposerSend(t *testing.T) {
	m := roomWithTimeline(t, bobMsg)
	m, _ = update(t, m, "i", "hey there")
	if m.focus != focusComposer || m.composer.Value() != "hey there" {
		t.Fatalf("focus=%d value=%q", m.focus, m.composer.Value())
	}
	// q types into the composer instead of quitting
	m, _ = update(t, m, "q")
	m, cmd := update(t, m, "enter")
	if cmd == nil || m.composer.Value() != "" {
		t.Errorf("enter should send and clear: value=%q", m.composer.Value())
	}

	// A bad command keeps the text so it can be fixed
	m, _ = update(t, m, "/join")
	m, _ = update(t, m, "enter")
	if m.composer.Value() != "/join" || m.status == "" {
		t.Errorf("usage error: value=%q status=%q", m.composer.Value(), m.status)
	}
	m, _ = update(t, m, "esc")
	if m.focus != focusTimeline {
		t.Errorf("esc should leave the composer, focus=%d", m.focus)
	}
}

func TestReplyEditDelete(t *testing.T) {
	m := roomWithTimeline(t, bobMsg, myMsg)

	// Cursor starts on the newest message (mine): edit fills the composer
	m, _ = update(t, m, "e")
	if m.editing != "$2" || m.composer.Value() != "hello" || m.composerTitle() != "EDITING" {
		t.Fatalf("edit: editing=%q value=%q", m.editing, m.composer.Value())
	}
	m, _ = update(t, m, "esc")
	if m.editing != "" || m.composer.Value() != "" {
		t.Errorf("esc should drop the edit: %q %q", m.editing, m.composer.Value())
	}

	// k moves to Bob's message: not editable, but repliable
	m, _ = update(t, m, "k", "e")
	if m.editing != "" || m.status == "" {
		t.Errorf("edited someone else's message")
	}
	m, _ = update(t, m, "R")
	if m.replyTo != "$1" || m.focus != focusComposer || m.composerTitle() != "REPLYING TO BOB" {
		t.Errorf("reply: replyTo=%q focus=%d title=%q", m.replyTo, m.focus, m.composerTitle())
	}
	m, _ = update(t, m, "esc", "d")
	if m.confirmDelete != "$1" {
		t.Fatalf("delete should ask first")
	}
	m, _ = update(t, m, "n")
	if m.confirmDelete != "" {
		t.Errorf("n should cancel")
	}
}

func TestCursorFollowsBottom(t *testing.T) {
	m := roomWithTimeline(t, bobMsg, myMsg)
	m, _ = update(t, m, "k")
	if m.cursorMsg != "$1" {
		t.Fatalf("k: cursor=%q", m.cursorMsg)
	}
	m, _ = update(t, m, "j")
	if m.cursorMsg != "" {
		t.Errorf("j back at the bottom should follow new messages, cursor=%q", m.cursorMsg)
	}

	m, _ = update(t, m, "v", "k")
	if lo, hi := m.selectedRange(); lo != 0 || hi != 1 {
		t.Errorf("visual range %d-%d", lo, hi)
	}
	m, _ = update(t, m, "esc")
	if m.anchor != "" || m.focus != focusTimeline {
		t.Errorf("esc should end the selection first")
	}
}

func TestRoomFilter(t *testing.T) {
	m := roomWithTimeline(t)
	m, _ = update(t, m, "esc", "/", "bee")
	if got := m.roomList(); len(got) != 1 || got[0].ID != "!b" {
		t.Fatalf("filter: %+v", got)
	}
	m, _ = update(t, m, "enter")
	if m.filtering || len(m.roomList()) != 1 {
		t.Errorf("enter keeps the filter")
	}
	m, _ = update(t, m, "esc")
	if len(m.roomList()) != 2 || m.rooms[m.cursorRooms].ID != "!b" {
		t.Errorf("esc clears the filter and stays on the room: %d rooms, cursor=%d", len(m.roomList()), m.cursorRooms)
	}
}

func TestParseCommand(t *testing.T) {
	tests := []struct{ in, name, args string }{
		{"/me waves", "me", "waves"},
		{"/JOIN  #a:b ", "join", "#a:b"},
		{"/leave", "leave", ""},
		{"/me line one\nline two", "me", "line one\nline two"},
	}
	for _, tt := range tests {
		name, args, ok := parseCommand(tt.in)
		if !ok || name != tt.name || args != tt.args {
			t.Errorf("%q: got %q %q %v", tt.in, name, args, ok)
		}
	}
	for _, in := range []string{"hello", "//not a command"} {
		if _, _, ok := parseCommand(in); ok {
			t.Errorf("%q parsed as a command", in)
		}
	}
}

func TestCompletions(t *testing.T) {
	members := []matrix.Member{{ID: "@bob:x", Name: "Bob"}, {ID: "@bea:x", Name: "Bea"}, {ID: "@carl:x", Name: "Carl"}}
	rooms := []matrix.Room{{Alias: "#dev:x"}, {Alias: "#design:x"}, {}}
	tests := []struct {
		word  string
		first bool
		want  string
	}{
		{"/sh", true, "/shrug"},
		{"/sh", false, ""},
		{"@b", false, "@bea:x @bob:x"},
		{"@car", false, "@carl:x"},
		{"#de", false, "#design:x #dev:x"},
		{":thumbs", false, "👎 👍"},
		{":pinea", false, "🍍"},
		{":", false, ""},
		{"plain", false, ""},
	}
	for _, tt := range tests {
		if got := strings.Join(completions(tt.word, tt.first, members, rooms), " "); got != tt.want {
			t.Errorf("%q: got %q, want %q", tt.word, got, tt.want)
		}
	}
}

func TestCompleteAtCursor(t *testing.T) {
	m := roomWithTimeline(t)
	m, _ = update(t, m, "i")
	m.composer.SetValue("hi :thumbs\nsee you")
	m.composer.CursorUp()
	m.composer.CursorEnd()
	m, _ = update(t, m, "tab", "!")
	if got := m.composer.Value(); got != "hi 👍!\nsee you" {
		t.Errorf("multiline: %q", got)
	}

	m.composer.SetValue("säy :thum later")
	m.composer.SetCursorColumn(9)
	m, _ = update(t, m, "tab", "!")
	if got := m.composer.Value(); got != "säy 👍! later" {
		t.Errorf("mid line: %q", got)
	}

	m.composer.SetValue("/sh")
	m, _ = update(t, m, "tab", "x")
	if got := m.composer.Value(); got != "/shrug x" {
		t.Errorf("end: %q", got)
	}
}

func TestTextCommands(t *testing.T) {
	var m model
	for _, tt := range []struct{ name, args, want string }{
		{"shrug", "", `¯\_(ツ)_/¯`},
		{"tableflip", "", `(╯°□°)╯︵ ┻━┻`},
		{"unflip", "ok", `┬─┬ノ( º _ ºノ) ok`},
		{"lenny", "hm", `( ͡° ͜ʖ ͡°) hm`},
	} {
		d, _, errText := m.runCommand(tt.name, tt.args)
		if errText != "" || d.Text != tt.want || d.Format != matrix.FormatPlain {
			t.Errorf("/%s %s: %+v %q", tt.name, tt.args, d, errText)
		}
	}
	if d, _, _ := m.runCommand("spoiler", "x"); d == nil || d.Format != matrix.FormatSpoiler {
		t.Errorf("/spoiler: %+v", d)
	}
	if _, _, errText := m.runCommand("spoiler", ""); errText == "" {
		t.Error("/spoiler without text")
	}
}

func TestTabLeavesComposer(t *testing.T) {
	base := roomWithTimeline(t, bobMsg)
	base, _ = update(t, base, "i")
	for _, text := range []string{"", "hello", "@nobody "} {
		m := base
		m.composer.SetValue(text)
		next, _ := update(t, m, "tab")
		prev, _ := update(t, m, "shift+tab")
		if next.focus != focusRooms || prev.focus != focusTimeline || next.composer.Value() != text || next.composer.Focused() {
			t.Errorf("%q: tab to %d, shift+tab to %d, draft %q", text, next.focus, prev.focus, next.composer.Value())
		}
	}
	// A word that could be completed keeps the focus: the next keys are text
	base.composer.SetValue(":nosuchemoji")
	if m, _ := update(t, base, "tab"); m.focus != focusComposer {
		t.Error("a failed completion left the composer")
	}
}

func TestShortcodeToEmoji(t *testing.T) {
	for in, want := range map[string]string{
		":+1:": "👍", ":thumbsup:": "👍", " :pineapple: ": "🍍", ":it:": "🇮🇹", ":heart:": "❤️",
		":nope_not_real:": ":nope_not_real:", "🎉": "🎉",
	} {
		if got := shortcodeToEmoji(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestSplitMentions(t *testing.T) {
	text, styled := "", 0
	for _, sp := range splitMentions("hi Me and @bob:example.org, Bob", subtleStyle, []string{"Bob"}, []string{"@me:example.org", "Me"}) {
		text += sp.Text
		if sp.Style.GetForeground() != subtleStyle.GetForeground() {
			styled++
		}
	}
	if text != "hi Me and @bob:example.org, Bob" || styled != 3 {
		t.Errorf("text=%q styled=%d, want the same text with 3 mentions", text, styled)
	}
}

// Quitting must not wait in Update: that freezes the screen. The state is
// saved by Close.
func TestQuitThenClose(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	m := testModel(t)
	acc := config.AppCredentials.Account
	acc.Homeserver = "http://127.0.0.1:1" // Nothing answers
	if err := m.startClient(acc); err != nil {
		t.Fatal(err)
	}
	m.client.Start()
	dir, err := config.DataDir()
	if err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(dir, "state.json")
	for _, k := range []string{"q", "ctrl+c"} {
		var cmd tea.Cmd
		m, cmd = press(t, m, k)
		if cmd == nil {
			t.Fatalf("%s does not quit", k)
		}
		if _, ok := cmd().(tea.QuitMsg); !ok {
			t.Fatalf("%s does not quit", k)
		}
	}
	if _, err := os.Stat(state); err == nil {
		t.Error("stopped in Update")
	}
	Close(m)
	if _, err := os.Stat(state); err != nil {
		t.Error(err)
	}
	Close(nil)
}

func TestLogoutLeavesNothing(t *testing.T) {
	m := roomWithTimeline(t, bobMsg, myMsg)
	m, cmd := press(t, m, "ctrl+l", "y")
	if cmd == nil || !m.loading {
		t.Fatal("no logout")
	}
	if again, _ := press(t, m, "ctrl+l"); again.confirmLogout {
		t.Error("asks to log out twice")
	}
	m, _ = press(t, m, "k", "R", "draft")
	m.showHelp, m.reacting, m.confirmDelete, m.typingSent = true, true, "$1", time.Now()
	m = feed(feed(m, tea.ImageSupportMsg{Protocol: tea.ImageProtocolSixel, CellWidth: 9, CellHeight: 18}), logoutResultMsg{err: errTest})
	if m.art.cell.X != 9 || m.art.px.Y != 18 {
		t.Errorf("forgot how the terminal shows pictures: %+v", m.art)
	}
	if m.viewMode != viewLogin || m.loading || !strings.Contains(m.loginErr, "boom") || m.width != 140 {
		t.Fatalf("view %d loading %v error %q width %d", m.viewMode, m.loading, m.loginErr, m.width)
	}
	if m.focus != focusRooms || m.showHelp || m.reacting || m.confirmDelete != "" || !m.typingSent.IsZero() || m.composer.Value() != "" || len(m.drafts) != 0 {
		t.Error("state of the old login kept")
	}
	if acc := config.CurrentAccount(); acc.AccessToken != "" || acc.UserID == "" {
		t.Errorf("credentials: %+v", acc)
	}
}

type fakeLogin struct{ browserLogin }

func TestCancelledBrowserLogin(t *testing.T) {
	m := feed(testModel(t), logoutResultMsg{})
	old, current := &fakeLogin{}, &fakeLogin{}
	m.browser, m.loading = current, true
	if m = feed(m, loginResultMsg{err: errTest, login: old}); m.browser != current || !m.loading || m.loginErr != "" {
		t.Error("a cancelled login ended the new one")
	}
	if m = feed(m, loginResultMsg{err: errTest, login: current}); m.browser != nil || m.loading || m.loginErr == "" {
		t.Error("the error of the login does not show")
	}
}

func TestEmojiSuggestions(t *testing.T) {
	// A new model each time: copies share the text of the composer
	typed := func() model {
		m := testModel(t)
		m.openRoom, m.rooms = "!a", []matrix.Room{{ID: "!a", Name: "a"}}
		m.focus = focusComposer
		m.composer.Focus()
		m, _ = press(t, m, "h", "i", "space", ":", "s")
		if got := m.suggestions(); got != nil {
			t.Fatalf("list after one character: %v", got)
		}
		m, _ = press(t, m, "m")
		return m
	}
	m := typed()
	list := m.suggestions()
	if len(list) != maxSuggestions || !strings.HasPrefix(list[0], "sm") {
		t.Fatalf("suggestions %v", list)
	}
	if !strings.Contains(m.render(), ":"+list[0]+":") {
		t.Error("the list is not on screen")
	}

	// A click on the list does not reach the messages under it
	l := m.layout()
	click := tea.MouseClickMsg{X: m.width / 2, Y: l.timelineH, Button: tea.MouseLeft}
	if next, _ := m.Update(click); next.(model).focus != focusComposer {
		t.Error("a click on the list left the composer")
	}

	// esc closes the list and stays; the next one leaves the composer
	m, _ = press(t, m, "esc")
	if m.suggestions() != nil || m.focus != focusComposer {
		t.Fatal("esc did not only close the list")
	}
	if m, _ = press(t, m, "i"); m.suggestions() != nil {
		t.Error("the list came back for the same word")
	}
	if m, _ = press(t, m, "esc"); m.focus == focusComposer {
		t.Error("second esc stayed in the composer")
	}

	for _, k := range []string{"enter", "tab"} {
		m, _ := press(t, typed(), "down", "down", "up", k)
		if want := "hi " + emojiShortcodes[list[1]]; m.composer.Value() != want {
			t.Errorf("%s: %q, want %q", k, m.composer.Value(), want)
		}
		if m, _ = press(t, m, "ctrl+z"); m.composer.Value() != "hi :sm" {
			t.Errorf("undo gave %q", m.composer.Value())
		}
	}

	if got := matchEmoji("smile"); got[0] != "smile" {
		t.Errorf("exact match is not first: %v", got)
	}
}
