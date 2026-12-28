package ui

import (
	"testing"

	"github.com/MattiaPun/MxTUI/internal/matrix"
)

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
