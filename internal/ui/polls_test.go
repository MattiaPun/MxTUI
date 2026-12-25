package ui

import (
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
	shows(t, "poll", m, "[poll] Lunch?", "• Pizza", " 1 · 33%", "✓ Soup", " 2 · 66%", "3 votes")

	// The rendered lines are cached: a new vote must still show
	next := pollMsg(1)
	next.Poll.Votes["@dave:example.org"] = matrix.PollVote{Answers: []string{"a"}}
	next.Poll.Ended = true
	m.timeline = []matrix.Message{next}
	shows(t, "new vote", m, " 2 · 50%", "4 votes · the poll has ended")

	next = pollMsg(1)
	next.Poll.Disclosed = false
	m.timeline = []matrix.Message{next}
	shows(t, "undisclosed", m, "✓ Soup", "votes show when the poll ends")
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
		fills(t, "poll", resize(roomWithTimeline(t, msg), size[0], size[1]))
	}
}
