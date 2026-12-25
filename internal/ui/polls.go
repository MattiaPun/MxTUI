package ui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/MattiaPun/MxTUI/internal/matrix"
)

const pollBar = 20 // Widest bar of an answer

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
	switch {
	case p.Ended:
		state += " · the poll has ended"
	case !p.Disclosed:
		state = "votes show when the poll ends"
	}
	return append(lines, wrap(subtleStyle.Render(state), width)...)
}
