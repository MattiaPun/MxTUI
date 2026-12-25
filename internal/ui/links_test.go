package ui

import (
	"strings"
	"testing"

	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
)

func TestOpenLinks(t *testing.T) {
	open := func(body string, keys ...string) (model, bool) {
		msg := bobMsg
		msg.Body = body
		m, cmd := update(t, roomWithTimeline(t, msg), append([]string{"o"}, keys...)...)
		return m, cmd != nil
	}
	if m, ran := open("no link"); ran || !strings.Contains(m.status, "no file or link") {
		t.Errorf("none: %q", m.status)
	}
	if m, ran := open("see https://x.org/a."); !ran || m.status != "opened https://x.org/a" || m.rs.popup != ropNone {
		t.Errorf("one: %q", m.status)
	}
	two := "https://x.org/1 https://x.org/2"
	if m, ran := open(two); ran || m.rs.popup != ropLinks || len(m.rs.links) != 2 {
		t.Errorf("two: popup=%d %q", m.rs.popup, m.rs.links)
	}
	if m, ran := open(two, "j", "j", "enter"); !ran || m.status != "opened https://x.org/2" || m.rs.popup != ropNone {
		t.Errorf("picked: %q popup=%d", m.status, m.rs.popup)
	}
	if m, _ := open(two, "esc"); m.rs.popup != ropNone || m.status != "" {
		t.Errorf("cancelled: %q", m.status)
	}

	// Matrix links stay here
	if m, _ := open("https://matrix.to/#/!b"); m.openRoom != "!b" || m.cursorRooms != 1 {
		t.Errorf("room: open=%s", m.openRoom)
	}
	if m, _ := open("https://matrix.to/#/!b/$x"); !m.jump.lookup || m.jump.room != "!b" || m.jump.event != "$x" {
		t.Errorf("message: %+v", m.jump)
	}
	m, _ := open("https://matrix.to/#/!new:y.org?via=z.org")
	if m.rs.popup != ropJoin || m.rs.room != "!new:y.org" || strings.Join(m.rs.via, "") != "z.org" {
		t.Errorf("unknown room: popup=%d room=%s via=%v", m.rs.popup, m.rs.room, m.rs.via)
	}
	if m, cmd := update(t, m, "n"); cmd != nil || m.rs.popup != ropNone {
		t.Error("joined without a yes")
	}
}

func TestLinkInSpoiler(t *testing.T) {
	msg := matrix.Message{ID: "$1", Sender: "@bob:example.org", Body: "https://x.org", HTML: `<span data-mx-spoiler>https://x.org</span>`}
	m, _ := update(t, roomWithTimeline(t, msg), "o")
	if strings.Contains(m.status, "x.org") {
		t.Errorf("hidden: %q", m.status)
	}
	if m, _ = update(t, m, "enter", "o"); m.status != "opened https://x.org" {
		t.Errorf("revealed: %q", m.status)
	}
}
