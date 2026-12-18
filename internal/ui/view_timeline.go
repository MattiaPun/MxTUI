package ui

import (
	"strings"
	"time"

	"github.com/MattiaPun/MxTUI/internal/config"
	"github.com/MattiaPun/MxTUI/internal/matrix"
	"github.com/charmbracelet/lipgloss"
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

	lines := timelineLines(m.timeline, width)
	end := len(lines) - m.scroll
	start := max(end-height, 0)
	visible := lines[start:max(end, start)]

	if m.paginating && start == 0 {
		visible = append([]string{subtleStyle.Render("Loading history...")}, visible...)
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
		right = append(right, warningStyle.Render(m.status))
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

// timelineLines renders messages grouped by sender, like Draft C: a 2-line
// avatar block, the sender and time, then the body indented under it.
// ponytail: re-renders the whole buffer per frame; cache per message if it gets slow.
func timelineLines(msgs []matrix.Message, width int) []string {
	var lines []string
	var prev *matrix.Message
	bodyWidth := max(width-len(indent), 1)

	for i := range msgs {
		msg := &msgs[i]

		if msg.Kind == matrix.KindState {
			for _, l := range wrap(msg.Body, bodyWidth) {
				lines = append(lines, indent+subtleStyle.Render(l))
			}
			prev = nil
			continue
		}

		body := wrap(styledBody(msg), bodyWidth)
		grouped := prev != nil && prev.Sender == msg.Sender && msg.Time.Sub(prev.Time) < groupingMinutes*time.Minute
		prev = msg

		if grouped {
			for _, l := range body {
				lines = append(lines, indent+l)
			}
			continue
		}

		if len(lines) > 0 {
			lines = append(lines, "")
		}
		nick := nickStyle(msg.Sender)
		avatar := nick.Render("▓▓") + " "
		stamp := subtleStyle.Render(msg.Time.Format(config.AppConfig.App.TimestampFormat))
		lines = append(lines, avatar+nick.Bold(true).Render(msg.SenderName)+" "+stamp)
		for j, l := range body {
			if j == 0 {
				lines = append(lines, avatar+l)
			} else {
				lines = append(lines, indent+l)
			}
		}
	}
	return lines
}

func styledBody(msg *matrix.Message) string {
	body := msg.Body
	switch msg.Kind {
	case matrix.KindNotice:
		body = subtleStyle.Render(body)
	case matrix.KindEmote:
		body = lipgloss.NewStyle().Italic(true).Render("* " + msg.SenderName + " " + body)
	case matrix.KindMedia:
		body = specialStyle.Render(body)
	case matrix.KindEncrypted:
		body = warningStyle.Render(body)
	case matrix.KindRedacted:
		body = filteredStyle.Italic(true).Render(body)
	}
	if msg.Edited {
		body += subtleStyle.Render(" (edited)")
	}
	return body + shieldMark(msg.Shield)
}

// wrap breaks text to width, keeping ANSI styles. Always returns at least one line.
func wrap(s string, width int) []string {
	return strings.Split(lipgloss.NewStyle().Width(width).Render(s), "\n")
}
