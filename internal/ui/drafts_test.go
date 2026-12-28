package ui

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/MattiaPun/MxTUI/internal/config"
	"github.com/MattiaPun/MxTUI/internal/matrix"
)

// sendFails sends the composer text and answers with an error, once then
// has run.
func sendFails(t *testing.T, m model, then ...string) model {
	t.Helper()
	to, d := m.place(), m.currentDraft()
	m, cmd := press(t, m, "enter")
	if cmd == nil {
		t.Fatal("nothing sent")
	}
	m, _ = press(t, m, then...)
	return feed(m, actionResultMsg{err: errors.New("offline"), to: to, unsent: &d})
}

func wantDraft(t *testing.T, m model, text, editing, replyTo string) {
	t.Helper()
	if m.composer.Value() != text || m.editing != editing || m.replyTo != replyTo {
		t.Errorf("draft %q editing %q reply to %q, want %q, %q, %q", m.composer.Value(), m.editing, m.replyTo, text, editing, replyTo)
	}
}

func TestDraftPerRoom(t *testing.T) {
	m := roomWithTimeline(t, bobMsg, myMsg)
	m, _ = press(t, m, "k", "R", "for bob")
	m.showRoom(matrix.Room{ID: "!b"}) // As a click on the room does
	wantDraft(t, m, "", "", "")
	m, _ = press(t, m, "i", "for bees", "esc", "esc", "k", "enter")
	wantDraft(t, m, "for bob", "", "$1")
	m, _ = press(t, m, "esc", "j", "enter")
	wantDraft(t, m, "for bees", "", "")
}

func TestDraftPerThread(t *testing.T) {
	m := threadModel(t, 160)
	m, _ = press(t, m, "i", "for the room", "esc", "enter")
	if !m.inThread {
		t.Fatal("no thread")
	}
	wantDraft(t, m, "", "", "")
	m, _ = press(t, m, "i", "for the thread", "esc", "esc")
	wantDraft(t, m, "for the room", "", "")
}

func TestEditCoversDraft(t *testing.T) {
	m := roomWithTimeline(t, bobMsg, myMsg)
	m, _ = press(t, m, "i", "long draft", "esc", "e")
	wantDraft(t, m, "hello", "$2", "")
	if m.composerTitle() != "EDITING, THEN 1 DRAFT" {
		t.Errorf("title %q", m.composerTitle())
	}
	cancelled, _ := press(t, m, "esc")
	wantDraft(t, cancelled, "long draft", "", "")
	sent, _ := press(t, m, "!", "enter")
	wantDraft(t, sent, "long draft", "", "")

	// Left with the mouse, then a reply: not with the text of the edit
	m = click(t, m, tea.MouseLeft, 60, 30)
	m, _ = press(t, m, "k", "R")
	wantDraft(t, m, "long draft", "", "$1")
}

// A command in place of the edited text ends the edit: the next message
// must not replace the old one.
func TestCommandEndsEdit(t *testing.T) {
	m := roomWithTimeline(t, bobMsg, myMsg)
	m, _ = press(t, m, "e")
	m.composer.SetValue("/topic new")
	m, _ = press(t, m, "enter")
	wantDraft(t, m, "", "", "")
}

func TestEditSpoiler(t *testing.T) {
	msg := myMsg
	msg.Body, msg.HTML = "[spoiler]", "<span data-mx-spoiler>the butler</span>"
	m := roomWithTimeline(t, bobMsg, msg)
	m, _ = press(t, m, "e")
	wantDraft(t, m, "/spoiler the butler", "$2", "")
}

func TestFailedSendComesBack(t *testing.T) {
	m := roomWithTimeline(t, bobMsg, myMsg)
	m, _ = press(t, m, "e", "!")
	m = sendFails(t, m)
	wantDraft(t, m, "hello!", "$2", "")
	if m.status == "" {
		t.Error("no error shown")
	}

	// The user went on typing: the failed one waits for its turn
	m = roomWithTimeline(t, bobMsg, myMsg)
	m, _ = press(t, m, "i", "one")
	m = sendFails(t, m, "two")
	wantDraft(t, m, "two", "", "")
	m, _ = press(t, m, "enter")
	wantDraft(t, m, "one", "", "")

	// Two in a row keep their order
	m = roomWithTimeline(t, bobMsg, myMsg)
	for _, text := range []string{"one", "two"} {
		m = feed(m, actionResultMsg{err: errors.New("offline"), to: m.place(), unsent: &draft{text: text}})
	}
	wantDraft(t, m, "one", "", "")
	m, _ = press(t, m, "i", "enter")
	wantDraft(t, m, "two", "", "")

	// In another room by now
	m = roomWithTimeline(t, bobMsg, myMsg)
	m, _ = press(t, m, "k", "R", "for bob")
	m = sendFails(t, m, "esc", "esc", "j", "enter")
	wantDraft(t, m, "", "", "")
	m, _ = press(t, m, "esc", "k", "enter")
	wantDraft(t, m, "for bob", "", "$1")
}

// A failed thread reply must not go to the whole room.
func TestFailedThreadReplyStaysInThread(t *testing.T) {
	m := threadModel(t, 160)
	m, _ = press(t, m, "enter", "i", "for the thread")
	m = sendFails(t, m, "esc", "esc")
	if m.inThread {
		t.Fatal("thread still open")
	}
	wantDraft(t, m, "", "", "")
	m, _ = press(t, m, "enter")
	wantDraft(t, m, "for the thread", "", "")
}

// The server may have taken a message although the answer got lost. Sending
// it again must not show it twice.
func TestRetryKeepsTransaction(t *testing.T) {
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/send/") {
			sent = append(sent, r.URL.Path)
			w.WriteHeader(http.StatusForbidden)
		}
		_, _ = w.Write([]byte(`{"errcode":"M_UNKNOWN"}`))
	}))
	defer srv.Close()
	m := roomWithTimeline(t, bobMsg)
	acc := config.AppCredentials.Account
	acc.Homeserver = srv.URL
	if err := m.startClient(acc); err != nil {
		t.Fatal(err)
	}
	send := func() {
		var cmd tea.Cmd
		m, cmd = press(t, m, "enter")
		if cmd == nil {
			t.Fatal("nothing to send")
		}
		msg := cmd()
		if batch, ok := msg.(tea.BatchMsg); ok { // Stops typing first
			msg = batch[len(batch)-1]()
		}
		m = feed(m, msg)
	}
	m, _ = press(t, m, "i", "hey")
	send()
	send()
	m, _ = press(t, m, "!")
	send()
	if len(sent) != 3 || sent[0] != sent[1] || sent[1] == sent[2] {
		t.Errorf("transactions %q: want the same for the same text only", sent)
	}
}

func TestFailedReadMarkerIsSentAgain(t *testing.T) {
	m := testModel(t)
	m.readSent["!a"] = "$1"
	m = feed(m, actionResultMsg{err: errors.New("offline"), unread: "!a", unreadID: "$1"})
	if m.readSent["!a"] != "" || m.status != "" {
		t.Errorf("sent %q, status %q", m.readSent["!a"], m.status)
	}
	m.readSent["!a"] = "$2"
	m = feed(m, actionResultMsg{err: errors.New("offline"), unread: "!a", unreadID: "$1"})
	if m.readSent["!a"] != "$2" {
		t.Error("an old failure forgot the newer marker")
	}
}

func TestEscClosesRoom(t *testing.T) {
	m, _ := press(t, roomWithTimeline(t, bobMsg), "esc")
	if m.openRoom != "" || m.focus != focusRooms {
		t.Fatalf("open=%q focus=%d", m.openRoom, m.focus)
	}
}

func TestComposerUndo(t *testing.T) {
	m, _ := press(t, roomWithTimeline(t, bobMsg), "i", "o", "n", "e", "space", "t", "w", "o", "backspace")
	for _, want := range []string{"one two", "one", ""} {
		if m, _ = press(t, m, "ctrl+z"); m.composer.Value() != want {
			t.Fatalf("got %q, want %q", m.composer.Value(), want)
		}
	}
}

func TestEmojiAsYouType(t *testing.T) {
	for typed, want := range map[string]string{
		"hi :thumbsup:":                "hi 👍",
		":sob:":                        "😭",
		":thumbs_up:":                  "👍",
		":clown:":                      "🤡",
		":thumbs_up_medium_skin_tone:": "👍🏽",
		":flag_italy:":                 "🇮🇹",
		":pinata:":                     "🪅",
		"10:party:":                    "10:party:",
		"`:party:":                     "`:party:",
		":nope:":                       ":nope:",
	} {
		m, _ := press(t, roomWithTimeline(t, bobMsg), "i")
		for _, r := range typed {
			k := string(r)
			if k == " " {
				k = "space"
			}
			m, _ = press(t, m, k)
		}
		if got := m.composer.Value(); got != want {
			t.Errorf("%q: got %q, want %q", typed, got, want)
		}
	}
}
