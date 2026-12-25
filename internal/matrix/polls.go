package matrix

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// Polls (MSC3381). Clients use the unstable event names.

const maxPollAnswers = 20 // The MSC ignores the rest

// Poll is a question with the votes that are loaded.
type Poll struct {
	Question  string
	Answers   []PollAnswer // Never changed once set
	Max       int          // Answers a user may pick
	Disclosed bool         // Everyone sees the votes before the end
	Ended     bool
	EndedAt   time.Time
	Votes     map[string]PollVote `json:",omitempty"` // By user ID
}

type PollAnswer struct {
	ID   string
	Text string
}

// PollVote is the newest response of a user, as sent: Picks checks it.
type PollVote struct {
	EventID string
	Answers []string
	At      time.Time
}

// ShowsVotes reports whether the user may see the votes now.
func (p *Poll) ShowsVotes() bool { return p.Disclosed || p.Ended }

// Picks are the answers a user voted for. A response with an unknown answer
// does not count at all.
func (p *Poll) Picks(user string) []string {
	var picks []string
	for _, answer := range p.Votes[user].Answers {
		if !slices.ContainsFunc(p.Answers, func(a PollAnswer) bool { return a.ID == answer }) {
			return nil
		}
		if len(picks) < p.Max && !slices.Contains(picks, answer) {
			picks = append(picks, answer)
		}
	}
	return picks
}

// Tally counts the votes by answer ID, and the users who voted.
func (p *Poll) Tally() (votes map[string]int, voters int) {
	votes = make(map[string]int)
	for user := range p.Votes {
		picks := p.Picks(user)
		if len(picks) > 0 {
			voters++
		}
		for _, answer := range picks {
			votes[answer]++
		}
	}
	return votes, voters
}

// show is a copy for the UI: sync changes the votes in place.
func (p *Poll) show() *Poll {
	out := *p
	out.Question = clean(p.Question)
	out.Answers = slices.Clone(p.Answers)
	for i := range out.Answers {
		out.Answers[i].Text = OneLine(out.Answers[i].Text)
	}
	out.Votes = maps.Clone(p.Votes)
	return &out
}

// setPoll fills in the question and the answers, and keeps the votes. The
// body stands for the poll where only text shows.
func (m *Message) setPoll(start event.PollStart) {
	poll := Poll{Question: strings.TrimSpace(start.Question.GetText()), Disclosed: strings.HasSuffix(start.Kind, ".disclosed")}
	m.Body = "[poll] " + poll.Question
	for _, a := range start.Answers {
		known := func(b PollAnswer) bool { return b.ID == a.ID }
		if len(poll.Answers) == maxPollAnswers || a.ID == "" || slices.ContainsFunc(poll.Answers, known) {
			continue
		}
		poll.Answers = append(poll.Answers, PollAnswer{a.ID, a.GetText()})
		m.Body += fmt.Sprintf("\n%d. %s", len(poll.Answers), OneLine(a.GetText()))
	}
	poll.Max = max(min(start.MaxSelections, len(poll.Answers)), 1)
	if m.Poll != nil {
		poll.Votes, poll.Ended, poll.EndedAt = m.Poll.Votes, m.Poll.Ended, m.Poll.EndedAt
	}
	m.Kind, m.Poll = KindPoll, &poll
}

// Vote answers a poll, in place of an earlier vote. No answers takes the
// vote back. Sync brings the result.
func (c *Client) Vote(ctx context.Context, roomID, pollID string, answers []string) error {
	rid := id.RoomID(roomID)
	req, err := c.sendRequest(rid, c.NewTxn())
	if err != nil {
		return err
	}
	_, err = c.cli.SendMessageEvent(ctx, rid, event.EventUnstablePollResponse, &event.PollResponseEventContent{
		RelatesTo: event.RelatesTo{Type: event.RelReference, EventID: id.EventID(pollID)},
		Response:  event.PollResponse{Answers: append([]string{}, answers...)}, // Never null
	}, req)
	return err
}

// isPollRelation reports votes, and the end or an edit of a poll.
func isPollRelation(evt *event.Event) bool {
	switch evt.Type {
	case event.EventUnstablePollResponse, event.EventUnstablePollEnd:
		return true
	case event.EventUnstablePollStart:
		content, ok := evt.Content.Parsed.(*event.PollStartEventContent)
		return ok && content.RelatesTo != nil && content.RelatesTo.Type == event.RelReplace
	}
	return false
}

// applyPollRelation is applyRelation for the events of isPollRelation. The
// result does not depend on their order: pagination brings the newest first.
func (c *Client) applyPollRelation(r *roomData, evt *event.Event) bool {
	var content struct { // mautrix knows no content for the end of a poll
		RelatesTo  event.RelatesTo    `json:"m.relates_to"`
		Response   event.PollResponse `json:"org.matrix.msc3381.poll.response"`
		NewContent *struct {
			Start event.PollStart `json:"org.matrix.msc3381.poll.start"`
		} `json:"m.new_content"`
	}
	if json.Unmarshal(evt.Content.VeryRaw, &content) != nil {
		return true
	}
	msg := r.find(content.RelatesTo.EventID.String())
	if msg == nil || msg.Kind == KindEncrypted {
		return false
	}
	poll := msg.Poll
	if poll == nil {
		return true
	}
	at := time.UnixMilli(evt.Timestamp)

	switch evt.Type {
	case event.EventUnstablePollStart:
		if content.NewContent == nil || evt.Sender.String() != msg.Sender || at.Before(msg.EditedAt) {
			return true
		}
		msg.setPoll(content.NewContent.Start)
		msg.Edited, msg.EditedAt = true, at

	case event.EventUnstablePollResponse:
		user := evt.Sender.String()
		if old, voted := poll.Votes[user]; voted && at.Before(old.At) || poll.Ended && at.After(poll.EndedAt) {
			return true
		}
		if poll.Votes == nil {
			poll.Votes = make(map[string]PollVote)
		}
		answers := content.Response.Answers
		poll.Votes[user] = PollVote{evt.ID.String(), answers[:min(len(answers), maxPollAnswers)], at}

	case event.EventUnstablePollEnd:
		if evt.Sender.String() != msg.Sender {
			if pl := r.levels(); pl.GetUserLevel(evt.Sender) < pl.Redact() {
				return true
			}
		}
		if poll.Ended && !at.Before(poll.EndedAt) {
			return true // The first end counts
		}
		poll.Ended, poll.EndedAt = true, at
		maps.DeleteFunc(poll.Votes, func(_ string, v PollVote) bool { return v.At.After(at) })
	}
	c.changed[r.ID.String()] = true
	return true
}

// removeVote takes back a redacted response.
// ponytail: an older response of the same user does not count again until
// the poll is loaded anew.
func removeVote(msg *Message, eventID string) bool {
	if msg.Poll == nil {
		return false
	}
	before := len(msg.Poll.Votes)
	maps.DeleteFunc(msg.Poll.Votes, func(_ string, v PollVote) bool { return v.EventID == eventID })
	return len(msg.Poll.Votes) < before
}
