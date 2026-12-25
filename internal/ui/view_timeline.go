package ui

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"git.punjwani.pm/Mattia/MxTUI/internal/config"
	"git.punjwani.pm/Mattia/MxTUI/internal/format"
	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
	"github.com/charmbracelet/x/ansi"
)

const indent = "   " // Width of the 2-cell avatar plus a space

func (m model) timelineContent() string {
	width := m.timelineWidth()
	height := m.timelineBodyHeight()

	header := m.timelineHeader(width)
	if m.inThread {
		header = m.threadHeader(width)
	}
	room := m.openRoomData()
	if room == nil {
		kb := config.AppConfig.Keybinds
		hint := strings.Join(wrap(subtleStyle.Render("Select a room with "+join(kb.Navigation.Select)+". Press "+join(kb.Global.Help)+" for all keys."), width), "\n")
		if m.syncErr != "" {
			hint = strings.Join(wrap(warningStyle.Render(matrix.OneLine(m.syncErr)), width), "\n")
		}
		return header + "\n" + hint
	}
	if room.Invite {
		return header + "\n" + subtleStyle.Render("You are invited to this room.")
	}

	lines, owner := m.timelineRows()
	start, end := m.visibleRange(len(lines))
	visible := make([]string, 0, height+1)
	lo, hi := m.selectedRange()
	for i := start; i < end; i++ {
		gutter := " "
		if m.focus == focusTimeline && owner[i] >= lo && owner[i] <= hi {
			gutter = cursorFocusedStyle.Render("▌")
		}
		visible = append(visible, gutter+lines[i])
	}

	// Chat sticks to the bottom: pad short timelines on top
	for len(visible) < height {
		visible = append([]string{""}, visible...)
	}
	if len(visible) > height {
		visible = visible[len(visible)-height:]
	}

	return header + "\n" + strings.Join(visible, "\n")
}

// threadHeader is two lines too. The second one is the status when the thread
// hides the room header.
func (m model) threadHeader(width int) string {
	right := subtleStyle.Render(join(config.AppConfig.Keybinds.Global.Back) + " close")
	status := ""
	if m.threadLoading {
		status = "Loading thread..."
	}
	if m.layout().threadW > 0 {
		return headerLine(boldStyle.Render("THREAD"), right, width) + "\n" + subtleStyle.Render(status)
	}
	return headerLine(boldStyle.Render("THREAD"), right, width) + "\n" + m.statusLine(status, width)
}

// timelineHeader is two lines: the room with its state, then the last status.
func (m model) timelineHeader(width int) string {
	left := boldStyle.Render("MxTUI")
	var right []string // Most important first: the last ones go when space is short
	if room := m.openRoomData(); room != nil {
		left = boldStyle.Render(room.Name)
		if room.Topic != "" {
			left += subtleStyle.Render(" · " + matrix.OneLine(room.Topic))
		}
		if room.Encrypted {
			right = append(right, m.trustLabel(room.ID))
		}
	}
	sync := subtleStyle.Render(m.syncMode)
	if m.syncMode == matrix.ModeOffline {
		sync = warningStyle.Render(m.syncMode)
		right = append([]string{sync}, right...)
	}
	if st := m.e2ee.status; st.CrossSigning && !st.Verified {
		right = append(right, warningStyle.Render("unverified session ("+join(config.AppConfig.Keybinds.Other.VerifySession)+")"))
	}
	if m.syncMode != matrix.ModeOffline && lipgloss.Width(sync) <= width/2 {
		right = append(right, sync)
	}
	if room := m.openRoomData(); room != nil && len(room.Pinned) > 0 {
		right = append(right, subtleStyle.Render(fmt.Sprintf("%d pinned", len(room.Pinned))))
	}
	for len(right) > 1 && lipgloss.Width(strings.Join(right, "  ")) > width/2 {
		right = right[:len(right)-1]
	}
	rightText := ansi.Truncate(strings.Join(right, "  "), max(width/2, 1), "…")

	status := ""
	if m.paginating {
		status = "Loading history..."
	}
	return headerLine(left, rightText, width) + "\n" + m.statusLine(status, width)
}

// statusLine shows the last status, or else which popup waits for the user,
// or else what runs in the background.
func (m model) statusLine(background string, width int) string {
	text := m.status
	if notice, _ := m.e2ee.waiting(); text == "" && notice != "" {
		text = notice + ": press " + join(config.AppConfig.Keybinds.Other.VerifySession)
	}
	if text == "" {
		return subtleStyle.Render(background)
	}
	return warningStyle.Render(ansi.Truncate(matrix.OneLine(text), width, "…"))
}

func headerLine(left, right string, width int) string {
	left = ansi.Truncate(left, max(width-lipgloss.Width(right)-1, 1), "…")
	gap := strings.Repeat(" ", max(width-lipgloss.Width(left)-lipgloss.Width(right), 1))
	return left + gap + right
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// timelineRows renders the messages of the active pane, grouped by sender,
// like Draft C: a 2-line avatar, the sender and time, then the body indented
// under it, with the quoted reply above and reactions and read receipts
// below. owner maps each line to its message index, -1 for spacing.
// ponytail: joins the whole buffer per frame, only the bodies are cached.
func (m model) timelineRows() (lines []string, owner []int) {
	var me []string
	if m.client != nil {
		me = []string{m.client.UserID(), m.client.MyName(m.openRoom)}
	}
	width := m.timelineWidth()
	bodyWidth := max(width-len(indent), 1)
	msgs := m.timeline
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

	var prev *matrix.Message
	day := ""
	newAt := m.newLine()
	for i := range msgs {
		msg := &msgs[i]

		if d := dayText(msg.Time); d != day {
			day = d
			if len(lines) > 0 {
				add(-1, "")
			}
			add(-1, ruleLine(d, width, subtleStyle))
			prev = nil
		}

		if i == newAt {
			if prev != nil {
				add(-1, "")
			}
			add(-1, ruleLine("New messages", width, highlightStyle))
			prev = nil
		}

		if msg.Kind == matrix.KindState {
			for _, l := range wrap(msg.Body, bodyWidth) {
				add(i, indent+subtleStyle.Render(l))
			}
			prev = nil
			continue
		}

		if msg.ThreadNote {
			text := "↳ " + matrix.OneLine(msg.SenderName) + " in a thread: " + matrix.OneLine(firstLine(preview(msg)))
			add(i, indent+subtleStyle.Render(ansi.Truncate(text, bodyWidth, "…")))
			prev = nil
			continue
		}

		var body []string
		if msg.ReplyTo != "" {
			body = append(body, replyLine(byID[msg.ReplyTo], bodyWidth))
		}
		body = append(body, m.bodyLines(msg, bodyWidth, me)...)
		if len(msg.Reactions) > 0 {
			body = append(body, wrap(reactionsLine(msg, me), bodyWidth)...)
		}
		if msg.ThreadCount > 0 {
			body = append(body, threadLine(msg, bodyWidth))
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
		avatar := m.avatarLines(msg.Avatar, msg.Sender)
		stamp := subtleStyle.Render(msg.Time.Local().Format(config.AppConfig.App.TimestampFormat))
		add(i, avatar[0]+" "+nickStyle(msg.Sender).Bold(true).Render(ansi.Truncate(msg.SenderName, max(bodyWidth-lipgloss.Width(stamp)-1, 1), "…"))+" "+stamp)
		for j, l := range body {
			if j == 0 {
				add(i, avatar[1]+" "+l)
			} else {
				add(i, indent+l)
			}
		}
	}
	return lines, owner
}

func dayText(t time.Time) string {
	if t.IsZero() || config.AppConfig.App.DateFormat == "" {
		return ""
	}
	return t.Local().Format(config.AppConfig.App.DateFormat)
}

// ruleLine is a line across the pane with a text in the middle.
func ruleLine(text string, width int, style lipgloss.Style) string {
	if text == "" {
		return ""
	}
	text = ansi.Truncate(" "+matrix.OneLine(text)+" ", width, "…")
	side := max(width-lipgloss.Width(text), 0)
	return style.Render(strings.Repeat("─", side/2) + text + strings.Repeat("─", side-side/2))
}

// replyLine quotes the first line of the message replied to.
func replyLine(orig *matrix.Message, width int) string {
	text := "↳ reply to an older message"
	if orig != nil {
		text = "↳ " + orig.SenderName + ": " + firstLine(preview(orig))
	}
	return subtleStyle.Render(ansi.Truncate(text, width, "…"))
}

// threadLine sums up the thread below a message.
func threadLine(msg *matrix.Message, width int) string {
	noun := "replies"
	if msg.ThreadCount == 1 {
		noun = "reply"
	}
	text := fmt.Sprintf("↳ %d %s in thread", msg.ThreadCount, noun)
	if last := msg.ThreadLast; last != nil {
		text += " · " + last.SenderName + ": " + firstLine(preview(last))
	}
	return specialStyle.Render(ansi.Truncate(text, width, "…"))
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

var userIDRe = regexp.MustCompile(`@[a-zA-Z0-9._=\-/+]+:[a-zA-Z0-9.\-]+[a-zA-Z0-9]`)

// splitMentions colors pills and user IDs with special, and the own name
// with highlight. The rest keeps the base style.
func splitMentions(body string, base lipgloss.Style, pills, me []string) []format.Span {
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
		return []format.Span{{Text: body, Style: base}}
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

	var out []format.Span
	pos := 0
	for _, sp := range spans {
		if sp.start < pos {
			continue // Overlaps a span already styled
		}
		out = append(out, format.Span{Text: body[pos:sp.start], Style: base})
		style := base.Foreground(Theme.Special)
		if sp.me {
			style = base.Foreground(Theme.Highlight).Bold(true)
		}
		out = append(out, format.Span{Text: body[sp.start:sp.end], Style: style})
		pos = sp.end
	}
	return append(out, format.Span{Text: body[pos:], Style: base})
}

// wrap breaks text to width, keeping ANSI styles. Always returns at least one line.
func wrap(s string, width int) []string {
	return strings.Split(lipgloss.NewStyle().Width(width).Render(s), "\n")
}
