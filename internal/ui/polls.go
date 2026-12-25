package ui

import (
	"context"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"git.punjwani.pm/Mattia/MxTUI/internal/config"
	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
	"github.com/charmbracelet/x/ansi"
)

const (
	pollBar      = 20 // Widest bar of an answer
	pollQuestion = 3  // Most lines of the question in the popup
)

// pollLines are the lines below the question: the answers with their votes,
// our own marked, and the state of the poll.
func pollLines(p *matrix.Poll, width int, me []string) []string {
	var mine []string
	if len(me) > 0 {
		mine = p.Picks(me[0])
	}
	votes, voters := p.Tally()
	var lines []string
	for _, a := range p.Answers {
		mark := subtleStyle.Render("• ")
		if slices.Contains(mine, a.ID) {
			mark = specialStyle.Render("✓ ")
		}
		for i, l := range wrap(a.Text, max(width-2, 1)) {
			if i > 0 {
				mark = "  "
			}
			lines = append(lines, mark+l)
		}
		if p.ShowsVotes() {
			n, size := votes[a.ID], clamp(width-12, 1, pollBar) // Room for the numbers
			full := n * size / max(voters, 1)
			bar := specialStyle.Render(strings.Repeat("█", full)) + subtleStyle.Render(strings.Repeat("─", size-full))
			lines = append(lines, wrap("  "+bar+subtleStyle.Render(fmt.Sprintf(" %d · %d%%", n, n*100/max(voters, 1))), width)...)
		}
	}
	state := plural(voters, "vote")
	if !p.ShowsVotes() {
		state = "votes show when the poll ends"
	}
	if p.Ended {
		state += " · the poll has ended"
	} else {
		state += " · " + join(config.AppConfig.Keybinds.Navigation.Select) + " to vote"
	}
	return append(lines, wrap(subtleStyle.Render(state), width)...)
}

// openPoll opens the vote popup with our last vote picked.
func (m *model) openPoll(msg *matrix.Message) {
	switch {
	case msg.Poll.Ended:
		m.status = "the poll has ended"
		return
	case len(msg.Poll.Answers) == 0:
		m.status = "the poll has no answers"
		return
	}
	s, poll := &m.rs, *msg
	s.open(ropPoll, m.openRoom)
	s.poll, s.picked, s.idx = &poll, poll.Poll.Picks(m.client.UserID()), 0
	if len(s.picked) > 0 {
		s.idx = slices.IndexFunc(poll.Poll.Answers, func(a matrix.PollAnswer) bool { return a.ID == s.picked[0] })
	}
}

// pollKeys: enter votes for the selected answer. When the poll allows
// several, space picks them first.
func (m *model) pollKeys(key string) tea.Cmd {
	s, poll := &m.rs, m.rs.poll.Poll
	nav := config.AppConfig.Keybinds.Navigation
	answer := poll.Answers[s.idx].ID
	picked := slices.Clone(s.picked) // Bubble Tea copies the model: do not change the old one
	switch {
	case keyMatches(key, nav.Up):
		s.idx = max(s.idx-1, 0)
	case keyMatches(key, nav.Down):
		s.idx = min(s.idx+1, len(poll.Answers)-1)
	case key == "space" && poll.Max > 1:
		s.err = ""
		if i := slices.Index(picked, answer); i >= 0 {
			s.picked = slices.Delete(picked, i, i+1)
		} else if len(picked) == poll.Max {
			s.err = fmt.Sprintf("You can pick %d answers at most", poll.Max)
		} else {
			s.picked = append(picked, answer)
		}
	case keyMatches(key, nav.Select):
		client, room, id, status := m.client, s.room, s.poll.ID, "voted"
		if poll.Max == 1 {
			picked = []string{answer}
		} else if len(picked) == 0 {
			if len(poll.Picks(client.UserID())) == 0 {
				s.err = "Pick an answer with space first"
				return nil
			}
			status = "vote taken back"
		}
		s.busy, s.err = true, ""
		return memberCmd(status, func(ctx context.Context) error { return client.Vote(ctx, room, id, picked) })
	}
	return nil
}

// pollRows are the answers in the popup, scrolled to the selected one.
func (m model) pollRows(width, rows int) []string {
	s, poll := m.rs, m.rs.poll.Poll
	start := clamp(s.idx-rows+1, 0, len(poll.Answers)-1)
	var lines []string
	for i := start; i < min(start+rows, len(poll.Answers)); i++ {
		a := poll.Answers[i]
		cursor, mark := "  ", ""
		if i == s.idx {
			cursor = cursorFocusedStyle.Render("> ")
		}
		if poll.Max > 1 {
			mark = "[ ] "
		}
		if slices.Contains(s.picked, a.ID) {
			mark = "[x] "
			if poll.Max == 1 {
				mark = "✓ " // The vote we have now
			}
		}
		lines = append(lines, cursor+ansi.Truncate(mark+a.Text, width-2, "…"))
	}
	return lines
}
