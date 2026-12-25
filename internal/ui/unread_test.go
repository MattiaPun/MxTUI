package ui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
	"github.com/charmbracelet/x/ansi"
)

func TestNewMessagesLine(t *testing.T) {
	at := func(id, sender string, sec int64) matrix.Message {
		return matrix.Message{ID: id, Sender: "@" + sender + ":example.org", SenderName: sender, Body: "text " + id, Time: time.Unix(sec, 0)}
	}
	state := at("$s", "bob", 15)
	state.Kind = matrix.KindState
	m := roomWithTimeline(t, at("$1", "bob", 10), state, at("$2", "me", 16), at("$3", "bob", 20), at("$4", "bob", 21))

	if m.readAt = 0; m.newLine() >= 0 {
		t.Error("a line without a read receipt")
	}
	m.readAt = 12_000
	if i := m.newLine(); i != 3 {
		t.Fatalf("line at %d, want above $3", i)
	}
	fills(t, "line", m)
	view := ansi.Strip(m.render())
	if a, b, c := strings.Index(view, "text $2"), strings.Index(view, " New messages "), strings.Index(view, "text $3"); a < 0 || b < a || c < b {
		t.Errorf("order: %d %d %d", a, b, c)
	}
	if m.inThread = true; m.newLine() >= 0 {
		t.Error("a line in a thread")
	}
	m.inThread = false

	// It stays while more comes in, and goes when the user writes
	if m.followNew(); m.readAt == 0 {
		t.Error("an update removed the line")
	}
	sent, _ := update(t, m, "i", "hi", "enter")
	if sent.readAt != 0 {
		t.Error("the line stays after an answer")
	}

	// What comes in before the eyes of the user is not new
	m.readAt = 30_000
	if m.followNew(); m.readAt != 0 {
		t.Error("the next message would get a line")
	}
	m.readAt = 5_000 // The history does not reach it yet
	m.timeline = []matrix.Message{state}
	if m.followNew(); m.readAt == 0 {
		t.Error("gave up before the history was there")
	}

	// Looking away starts again below all that shows
	m.timeline = []matrix.Message{at("$1", "bob", 10), at("$3", "bob", 20)}
	if m = feed(m, tea.BlurMsg{}); m.newLine() >= 0 {
		t.Error("read messages are new")
	}
	m.followNew()
	m.timeline = append(m.timeline, at("$5", "bob", 40))
	if m = feed(m, tea.FocusMsg{}); m.newLine() != 2 {
		t.Errorf("line at %d after looking away", m.newLine())
	}
}

// The line takes space: the messages on the screen must not move for it.
func TestNewLineKeepsScroll(t *testing.T) {
	var msgs []matrix.Message
	for i := range 80 {
		msgs = append(msgs, matrix.Message{ID: string(rune('A' + i)), Sender: "@bob:example.org", SenderName: "bob", Body: "x", Time: time.Unix(int64(100+i), 0)})
	}
	m := roomWithTimeline(t, msgs...)
	m.atStart["!a"], m.readAt, m.scroll = true, 170_000, 20
	bottom := func() int {
		_, owner := m.timelineRows()
		_, end := m.visibleRange(len(owner))
		return owner[end-1]
	}
	before := bottom()
	if m = feed(m, tea.BlurMsg{}); m.newLine() >= 0 || bottom() != before {
		t.Errorf("bottom message %d, was %d", bottom(), before)
	}
}
