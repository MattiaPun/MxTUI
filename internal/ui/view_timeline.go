package ui

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/MattiaPun/MxTUI/internal/config"
	"github.com/MattiaPun/MxTUI/internal/matrix"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

const indent = "   " // Width of the 2-cell avatar plus a space

func (m model) timelineContent() string {
	width := m.timelineWidth()
	height := m.timelineBodyHeight()

	header := m.timelineHeader(width)
	room := m.openRoomData()
	if room == nil {
		hint := subtleStyle.Render("Select a room with enter.")
		if m.syncErr != "" {
			hint = warningStyle.Render(m.syncErr)
		}
		return header + "\n\n" + hint
	}
	if room.Invite {
		return header + "\n\n" + subtleStyle.Render("You are invited to this room. Accepting invites is not supported yet.")
	}

	lines, owner := m.timelineRows()
	end := len(lines) - m.scroll
	start := max(end-height, 0)
	visible := make([]string, 0, height+1)
	lo, hi := m.selectedRange()
	for i := start; i < max(end, start); i++ {
		gutter := " "
		if m.focus == focusTimeline && owner[i] >= lo && owner[i] <= hi {
			gutter = cursorFocusedStyle.Render("▌")
		}
		visible = append(visible, gutter+lines[i])
	}

	if m.paginating && start == 0 {
		visible = append([]string{" " + subtleStyle.Render("Loading history...")}, visible...)
	}

	// Chat sticks to the bottom: pad short timelines on top
	for len(visible) < height {
		visible = append([]string{""}, visible...)
	}
	if len(visible) > height {
		visible = visible[len(visible)-height:]
	}

	return header + "\n\n" + strings.Join(visible, "\n")
}

func (m model) timelineHeader(width int) string {
	left := lipgloss.NewStyle().Bold(true).Render("MxTUI")
	if room := m.openRoomData(); room != nil {
		left = lipgloss.NewStyle().Bold(true).Render(room.Name)
		if room.Topic != "" {
			left += subtleStyle.Render(" · " + firstLine(room.Topic))
		}
	}

	var right []string
	if room := m.openRoomData(); room != nil && room.Encrypted {
		right = append(right, m.trustLabel(room.ID))
	}
	if st := m.e2ee.status; st.CrossSigning && !st.Verified {
		right = append(right, warningStyle.Render("unverified session ("+join(config.AppConfig.Keybinds.Other.VerifySession)+")"))
	}
	if m.status != "" {
		right = append(right, warningStyle.Render(ansi.Truncate(m.status, width/2, "…")))
	}
	switch m.syncMode {
	case matrix.ModeOffline:
		right = append(right, warningStyle.Render(m.syncMode))
	default:
		right = append(right, subtleStyle.Render(m.syncMode))
	}
	rightText := strings.Join(right, "  ")

	leftWidth := max(width-lipgloss.Width(rightText)-1, 1)
	left = lipgloss.NewStyle().MaxWidth(leftWidth).Render(left)
	gap := strings.Repeat(" ", max(width-lipgloss.Width(left)-lipgloss.Width(rightText), 1))
	return left + gap + rightText
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// timelineRows renders the open room's timeline at the current width.
func (m model) timelineRows() ([]string, []int) {
	var me []string
	if m.client != nil {
		me = []string{m.client.UserID(), m.client.MyName(m.openRoom)}
	}
	return timelineLines(m.timeline, m.timelineWidth(), me)
}

// timelineLines renders messages grouped by sender, like Draft C: a 2-line
// avatar block, the sender and time, then the body indented under it, with
// the quoted reply above and reactions and read receipts below. owner maps
// each line to its message index, -1 for spacing. me holds the own user ID
// and name, highlighted where they appear.
// ponytail: re-renders the whole buffer per frame; cache per message if it gets slow.
func timelineLines(msgs []matrix.Message, width int, me []string) (lines []string, owner []int) {
	var prev *matrix.Message
	bodyWidth := max(width-len(indent), 1)
	byID := make(map[string]*matrix.Message, len(msgs))
	for i := range msgs {
		byID[msgs[i].ID] = &msgs[i]
	}
	add := func(i int, ls ...string) {
		for _, l := range ls {
			lines = append(lines, l)
			owner = append(owner, i)
		}
	}

	for i := range msgs {
		msg := &msgs[i]

		if msg.Kind == matrix.KindState {
			for _, l := range wrap(msg.Body, bodyWidth) {
				add(i, indent+subtleStyle.Render(l))
			}
			prev = nil
			continue
		}

		body := wrap(styledBody(msg, me), bodyWidth)
		if msg.ReplyTo != "" {
			body = append([]string{replyLine(byID[msg.ReplyTo], bodyWidth)}, body...)
		}
		if len(msg.Reactions) > 0 {
			body = append(body, wrap(reactionsLine(msg, me), bodyWidth)...)
		}
		if len(msg.SeenBy) > 0 {
			body = append(body, wrap(subtleStyle.Render("seen by "+strings.Join(msg.SeenBy, ", ")), bodyWidth)...)
		}

		grouped := prev != nil && prev.Sender == msg.Sender && msg.Time.Sub(prev.Time) < groupingMinutes*time.Minute
		prev = msg

		if grouped {
			for _, l := range body {
				add(i, indent+l)
			}
			continue
		}

		if len(lines) > 0 {
			add(-1, "")
		}
		nick := nickStyle(msg.Sender)
		avatar := nick.Render("▓▓") + " "
		stamp := subtleStyle.Render(msg.Time.Format(config.AppConfig.App.TimestampFormat))
		add(i, avatar+nick.Bold(true).Render(msg.SenderName)+" "+stamp)
		for j, l := range body {
			if j == 0 {
				add(i, avatar+l)
			} else {
				add(i, indent+l)
			}
		}
	}
	return lines, owner
}

// replyLine quotes the first line of the message replied to.
func replyLine(orig *matrix.Message, width int) string {
	text := "↳ reply to an older message"
	if orig != nil {
		text = "↳ " + orig.SenderName + ": " + firstLine(orig.Body)
	}
	return subtleStyle.Render(ansi.Truncate(text, width, "…"))
}

// reactionsLine aggregates reactions like Draft C: [+1 2] [🎉 1]. Our own
// reactions use the highlight color.
func reactionsLine(msg *matrix.Message, me []string) string {
	var parts []string
	for _, re := range msg.Reactions {
		style := subtleStyle
		for _, sender := range re.Events {
			if len(me) > 0 && sender == me[0] {
				style = highlightStyle
			}
		}
		parts = append(parts, style.Render(fmt.Sprintf("[%s %d]", re.Key, len(re.Events))))
	}
	return strings.Join(parts, " ")
}

func styledBody(msg *matrix.Message, me []string) string {
	body := msg.Body
	switch msg.Kind {
	case matrix.KindText:
		body = styleMentions(body, msg.Pills, me)
	case matrix.KindNotice:
		body = subtleStyle.Render(body)
	case matrix.KindEmote:
		body = lipgloss.NewStyle().Italic(true).Render("* "+msg.SenderName+" ") + styleMentions(body, msg.Pills, me)
	case matrix.KindMedia:
		body = specialStyle.Render(body)
	case matrix.KindEncrypted:
		body = warningStyle.Render(body)
	case matrix.KindRedacted:
		body = filteredStyle.Italic(true).Render(body)
	}
	if msg.Pending {
		body = filteredStyle.Render(msg.Body) + subtleStyle.Render(" (sending)")
	}
	if msg.Edited {
		body += subtleStyle.Render(" (edited)")
	}
	return body + shieldMark(msg.Shield)
}

var userIDRe = regexp.MustCompile(`@[a-zA-Z0-9._=\-/+]+:[a-zA-Z0-9.\-]+[a-zA-Z0-9]`)

// styleMentions colors pills and user IDs with special, and the own name
// with highlight.
func styleMentions(body string, pills, me []string) string {
	type span struct {
		start, end int
		me         bool
	}
	var spans []span
	for _, loc := range userIDRe.FindAllStringIndex(body, -1) {
		spans = append(spans, span{loc[0], loc[1], false})
	}
	find := func(needle string, isMe bool) {
		if needle == "" {
			return
		}
		for i := 0; ; {
			j := strings.Index(body[i:], needle)
			if j < 0 {
				return
			}
			spans = append(spans, span{i + j, i + j + len(needle), isMe})
			i += j + len(needle)
		}
	}
	for _, p := range pills {
		find(p, slices.Contains(me, p))
	}
	for _, name := range me {
		find(name, true)
	}
	if len(spans) == 0 {
		return body
	}
	// Leftmost first; at one spot the longest, then the own name
	sort.Slice(spans, func(i, j int) bool {
		a, b := spans[i], spans[j]
		if a.start != b.start {
			return a.start < b.start
		}
		if a.end != b.end {
			return a.end > b.end
		}
		return a.me && !b.me
	})

	var out strings.Builder
	pos := 0
	for _, sp := range spans {
		if sp.start < pos {
			continue // Overlaps a span already styled
		}
		out.WriteString(body[pos:sp.start])
		style := specialStyle
		if sp.me {
			style = highlightStyle.Bold(true)
		}
		out.WriteString(style.Render(body[sp.start:sp.end]))
		pos = sp.end
	}
	out.WriteString(body[pos:])
	return out.String()
}

// wrap breaks text to width, keeping ANSI styles. Always returns at least one line.
func wrap(s string, width int) []string {
	return strings.Split(lipgloss.NewStyle().Width(width).Render(s), "\n")
}
