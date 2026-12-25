package ui

import (
	"strings"
	"testing"

	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
)

func TestGoToReply(t *testing.T) {
	reply := func(id, to string) matrix.Message {
		return matrix.Message{ID: id, Sender: "@bob:example.org", SenderName: "Bob", Body: "re", ReplyTo: to}
	}
	m := roomWithTimeline(t, bobMsg, myMsg, reply("$3", "$1"))
	if m, _ = update(t, m, "O"); m.cursorMsg != "$1" || m.jump.event != "" {
		t.Fatalf("loaded: cursor=%q jump=%+v", m.cursorMsg, m.jump)
	}
	if m, _ = update(t, m, "O"); m.cursorMsg != "$1" || m.status == "" {
		t.Error("jumped from a message that is no reply")
	}

	m = roomWithTimeline(t, bobMsg, reply("$3", "$old"))
	start, cmd := update(t, m, "O")
	if cmd == nil || !start.jump.lookup || start.status != jumpStatus {
		t.Fatalf("no lookup: %+v", start.jump)
	}
	found := jumpMsg{room: "!a", event: "$old", msg: matrix.Message{ID: "$old"}}

	// History that loads meanwhile, or fails to, leaves the lookup alone
	for _, err := range []error{nil, errTest} {
		if m = feed(start, paginateResultMsg{roomID: "!a", more: true, err: err}); !m.jump.lookup {
			t.Errorf("history (%v) ended the lookup", err)
		}
	}
	if m = feed(start, found); m.jump.event != "$old" || m.jump.lookup || !m.paginating {
		t.Errorf("found: %+v paginating=%v", m.jump, m.paginating)
	}
	found.msg.ThreadRoot = "$root"
	if m = feed(start, found); m.threadRoot != "$root" || m.cursorMsg != "$old" {
		t.Errorf("in a thread: root=%q cursor=%q", m.threadRoot, m.cursorMsg)
	}
	failed := found
	failed.err = errTest
	if m = feed(start, failed); m.jump.event != "" || !strings.Contains(m.status, "boom") {
		t.Errorf("failed: %+v %q", m.jump, m.status)
	}
	m, _ = update(t, start, "k")
	if m = feed(m, found); m.threadRoot != "" || m.status != "" || m.jump.event != "" {
		t.Error("a late result moved the view after another key")
	}
}
