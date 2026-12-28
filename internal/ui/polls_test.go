package ui

import (
	"slices"
	"strings"
	"testing"

	"github.com/MattiaPun/MxTUI/internal/matrix"
	"github.com/charmbracelet/x/ansi"
)

func pollMsg(maxPicks int) matrix.Message {
	return matrix.Message{ID: "$p", Sender: "@me:example.org", SenderName: "Me", Kind: matrix.KindPoll, Body: "[poll] Lunch?\n1. Pizza\n2. Soup",
		Poll: &matrix.Poll{Question: "Lunch?", Max: maxPicks, Disclosed: true, Answers: []matrix.PollAnswer{{ID: "a", Text: "Pizza"}, {ID: "b", Text: "Soup"}},
			Votes: map[string]matrix.PollVote{"@me:example.org": {Answers: []string{"b"}}, "@bob:example.org": {Answers: []string{"b"}}, "@carol:example.org": {Answers: []string{"a"}}}}}
}

func TestPollShows(t *testing.T) {
	m := roomWithTimeline(t, pollMsg(1))
	shows(t, "poll", m, "[poll] Lunch?", "• Pizza", " 1 · 33%", "✓ Soup", " 2 · 66%", "3 votes · enter to vote")

	// The rendered lines are cached: a new vote must still show
	next := pollMsg(1)
	next.Poll.Votes["@dave:example.org"] = matrix.PollVote{Answers: []string{"a"}}
	next.Poll.Ended = true
	m.timeline = []matrix.Message{next}
	shows(t, "new vote", m, " 2 · 50%", "4 votes · the poll has ended")

	next = pollMsg(1)
	next.Poll.Disclosed = false
	m.timeline = []matrix.Message{next}
	shows(t, "undisclosed", m, "✓ Soup", "votes show when the poll ends · enter to vote")
	if view := ansi.Strip(m.render()); strings.Contains(view, "%") {
		t.Error("shows the votes before the end")
	}

	if m, _ = update(t, m, "e"); m.editing != "" {
		t.Error("edits a poll")
	}
}

func TestPollFits(t *testing.T) {
	long := strings.Repeat("long 日本 ", 60)
	msg := pollMsg(1)
	msg.Poll.Question = long
	for i := range 18 {
		msg.Poll.Answers = append(msg.Poll.Answers, matrix.PollAnswer{ID: string(rune('c' + i)), Text: long})
	}
	for _, size := range fitSizes {
		msg.Poll.Max = 1
		m := resize(roomWithTimeline(t, msg), size[0], size[1])
		fills(t, "poll", m)
		m, _ = update(t, m, "enter")
		shows(t, "vote", m, "Vote", "[enter] Vote", "[esc] Cancel", "> ✓ Soup")
		m.rs.poll.Poll.Max = 2
		m, _ = update(t, m, "G", "j", "j", "j", "j", "j", "j", "j", "j", "j", "j", "j", "j")
		m.rs.err = "failed " + long
		shows(t, "vote error", m, "[space] Pick", "[enter] Vote", "> [ ] long", "failed long")
	}
}

func TestPollCommand(t *testing.T) {
	m := roomWithTimeline(t)
	d, _, errText := m.runCommand("poll", "Lunch? |Pizza| Soup ")
	if errText != "" || d == nil || !slices.Equal(d.Poll, []string{"Lunch?", "Pizza", "Soup"}) {
		t.Errorf("%+v %q", d, errText)
	}
	for _, args := range []string{"", "Lunch?", "Lunch? | Pizza", "Lunch? | Pizza |", "| a | b", "q" + strings.Repeat("|a", 21)} {
		if d, _, errText := m.runCommand("poll", args); d != nil || errText == "" {
			t.Errorf("%q: %+v", args, d)
		}
	}
	m.editing = "$old"
	if d, _, _ := m.runCommand("poll", "q|a|b"); d != nil {
		t.Error("edits a message into a poll")
	}
}

func TestEndPoll(t *testing.T) {
	m := roomWithTimeline(t, pollMsg(1))
	m, _ = update(t, m, "enter")
	shows(t, "own poll", m, "[x] End poll")
	m, cmd := update(t, m, "x")
	if cmd != nil || m.rs.err == "" {
		t.Fatal("ends at the first press")
	}
	if m, cmd = update(t, m, "k", "x"); cmd != nil {
		t.Error("another key does not reset the question")
	}
	if m, cmd = update(t, m, "x"); cmd == nil || !m.rs.busy {
		t.Error("the second press does not end the poll")
	}

	other := pollMsg(1)
	other.Sender = "@bob:example.org"
	m = roomWithTimeline(t, other)
	m, _ = update(t, m, "enter")
	if m, cmd = update(t, m, "x", "x"); cmd != nil || strings.Contains(ansi.Strip(m.render()), "End poll") {
		t.Error("offers to end the poll of another user")
	}

	pending := pollMsg(1)
	pending.Pending = true
	m = roomWithTimeline(t, pending)
	if m, _ = update(t, m, "enter"); m.rs.popup != ropNone {
		t.Error("opens a poll that is not sent yet")
	}
}

func TestPollEndsWhileOpen(t *testing.T) {
	m := roomWithTimeline(t, pollMsg(1))
	m, _ = update(t, m, "enter")
	ended := pollMsg(1)
	ended.Poll.Ended = true
	for _, timeline := range [][]matrix.Message{{ended}, nil} {
		m.timeline = timeline
		shows(t, "ended", m, "The poll has ended", "[esc] Close")
		next, cmd := update(t, m, "enter")
		if cmd != nil || next.rs.err == "" {
			t.Error("votes on an ended poll")
		}
		if _, cmd = update(t, m, "x", "x"); cmd != nil {
			t.Error("ends an ended poll")
		}
	}
}

func TestVote(t *testing.T) {
	m := roomWithTimeline(t, pollMsg(1))
	m, _ = update(t, m, "enter")
	if m.rs.popup != ropPoll || m.rs.idx != 1 {
		t.Fatalf("popup %d on %d, want our vote selected", m.rs.popup, m.rs.idx)
	}
	m, cmd := update(t, m, "k", "enter")
	if cmd == nil || !m.rs.busy {
		t.Error("enter does not vote")
	}
	if m = feed(m, roomResultMsg{from: m.rs.opened, status: "voted"}); m.rs.popup != ropNone || m.status != "voted" {
		t.Errorf("popup %d status %q", m.rs.popup, m.status)
	}

	// Two of three
	msg := pollMsg(2)
	msg.Poll.Answers = append(msg.Poll.Answers, matrix.PollAnswer{ID: "c", Text: "Salad"})
	m.timeline = []matrix.Message{msg}
	m, _ = update(t, m, "enter", "k", " ")
	if got := strings.Join(m.rs.picked, " "); got != "b a" {
		t.Errorf("picked %q", got)
	}
	m, _ = update(t, m, "j", "j", " ")
	if len(m.rs.picked) != 2 || m.rs.err == "" {
		t.Errorf("picked %v of two at most", m.rs.picked)
	}
	m, _ = update(t, m, "k", " ", "k", " ")
	if len(m.rs.picked) != 0 {
		t.Errorf("picked %v", m.rs.picked)
	}
	if _, cmd = update(t, m, "enter"); cmd == nil {
		t.Error("cannot take the vote back")
	}
	delete(m.rs.poll.Poll.Votes, "@me:example.org")
	if m, cmd = update(t, m, "enter"); cmd != nil || m.rs.err == "" {
		t.Error("sends an empty first vote")
	}

	m, _ = update(t, m, "esc")
	msg.Poll.Ended, msg.ThreadCount = true, 1
	m.timeline = []matrix.Message{msg}
	if m, _ = update(t, m, "enter"); m.rs.popup != ropNone || m.status == "" || m.threadRoot != "" {
		t.Errorf("ended: popup %d status %q thread %q", m.rs.popup, m.status, m.threadRoot)
	}
}
