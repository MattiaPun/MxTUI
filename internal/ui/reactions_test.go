package ui

import (
	"fmt"
	"testing"

	"github.com/MattiaPun/MxTUI/internal/matrix"
)

func TestWhoReactedScroll(t *testing.T) {
	msg := bobMsg
	for i := range 30 {
		msg.Reactions = append(msg.Reactions, matrix.Reaction{Key: fmt.Sprint("r", i), Events: map[string]string{"$a": "@bob:example.org"}})
	}
	m := resize(roomWithTimeline(t, msg), 80, 24)
	m, _ = update(t, m, "W")
	for range 40 {
		m, _ = update(t, m, "j")
	}
	end := m.render()
	if m, _ = update(t, m, "k"); m.render() == end {
		t.Error("up does nothing past the end")
	}
}

func TestWhoReacted(t *testing.T) {
	msg := bobMsg
	msg.Reactions = []matrix.Reaction{
		{Key: "🎉", Events: map[string]string{"$a": "@carol:example.org", "$b": "@alice:example.org", "$c": "@carol:example.org"}},
		{Key: "+1", Events: map[string]string{"$d": "@bob:example.org"}},
	}
	m := roomWithTimeline(t, msg, myMsg)

	if next, _ := update(t, m, "W"); next.rs.popup != ropNone || next.status == "" {
		t.Errorf("no reactions: popup=%d status=%q", next.rs.popup, next.status)
	}
	m, _ = update(t, m, "k", "W")
	shows(t, "reactions", m, "Reactions", "🎉  alice, carol", "+1  bob")
	if m, _ = update(t, m, "esc"); m.rs.popup != ropNone {
		t.Error("esc keeps the popup")
	}
}

func TestWhoReactedAfterDeletion(t *testing.T) {
	msg := bobMsg
	msg.Reactions = []matrix.Reaction{{Key: "+1", Events: map[string]string{"$a": "@bob:example.org"}}}
	m, _ := update(t, roomWithTimeline(t, msg), "W")
	deleted := bobMsg
	deleted.Kind = matrix.KindRedacted
	m.timeline = []matrix.Message{deleted}
	shows(t, "deleted", m, "No reactions")
	m.timeline = nil
	shows(t, "gone", m, "The message is not loaded")
	if m, _ = update(t, m, "j", "k", "esc"); m.rs.popup != ropNone {
		t.Error("esc keeps the popup")
	}
}
