package ui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"git.punjwani.pm/Mattia/MxTUI/internal/format"
	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
)

const maxBodies = 5000 // Entries in the cache of rendered bodies

// bodyKey is everything the lines of a message body depend on.
type bodyKey struct {
	id, body, html, sender, pills, me, poll string

	kind            matrix.MessageKind
	shield          matrix.Shield
	edited, pending bool
	reveal          bool
	width           int
	art             int // Version of the art store, for attachments
}

// bodyLines renders the text of a message, or its attachment.
func (m model) bodyLines(msg *matrix.Message, width int, me []string) []string {
	key := bodyKey{
		id: msg.ID, body: msg.Body, html: msg.HTML, sender: msg.SenderName,
		pills: strings.Join(msg.Pills, "\x00"), me: strings.Join(me, "\x00"),
		kind: msg.Kind, shield: msg.Shield, edited: msg.Edited, pending: msg.Pending,
		reveal: m.revealed[msg.ID], width: width,
	}
	if msg.Media != nil {
		key.art = m.art.version
		key.html += "\x00" + msg.Media.URL
	}
	var poll []string
	if msg.Poll != nil {
		poll = pollLines(msg.Poll, width, me)
		key.poll = strings.Join(poll, "\n")
	}
	if lines, ok := m.bodies[key]; ok {
		return lines
	}
	if len(m.bodies) >= maxBodies {
		clear(m.bodies)
	}
	lines := append(m.renderBody(msg, width, me), poll...)
	m.bodies[key] = lines
	return lines
}

func (m model) renderBody(msg *matrix.Message, width int, me []string) []string {
	plain := lipgloss.NewStyle()
	o := format.Options{
		Width:  width,
		Reveal: m.revealed[msg.ID],
		Theme: format.Theme{
			Code:    codeStyle,
			Quote:   subtleStyle,
			Link:    plain.Foreground(Theme.Special).Underline(true),
			Mention: specialStyle,
			Me:      highlightStyle.Bold(true),
			Spoiler: plain.Foreground(Theme.Filtered).Background(Theme.Filtered),
			Subtle:  subtleStyle,
		},
	}
	if len(me) > 0 {
		o.Me = me[0]
	}
	mentions := func(text string, base lipgloss.Style) []format.Span {
		return splitMentions(text, base, msg.Pills, me)
	}

	switch msg.Kind {
	case matrix.KindText, matrix.KindMedia:
		o.Split = mentions
	case matrix.KindPoll:
		o.Split = mentions
		o.Prefix = []format.Span{{Text: "[poll] ", Style: specialStyle}}
	case matrix.KindNotice:
		o.Base = subtleStyle
	case matrix.KindEmote:
		o.Split = mentions
		o.Prefix = []format.Span{{Text: "* " + msg.SenderName + " ", Style: plain.Italic(true)}}
	case matrix.KindEncrypted:
		o.Base = warningStyle
	case matrix.KindRedacted:
		o.Base = filteredStyle.Italic(true)
	}
	if msg.Pending {
		o.Base, o.Split = filteredStyle, nil
		o.Suffix = append(o.Suffix, format.Span{Text: " (sending)", Style: subtleStyle})
	}
	if msg.Edited {
		o.Suffix = append(o.Suffix, format.Span{Text: " (edited)", Style: subtleStyle})
	}
	if mark := shieldMark(msg.Shield); mark.Text != "" {
		o.Suffix = append(o.Suffix, mark)
	}

	body := msg.Body
	if msg.Poll != nil {
		body = msg.Poll.Question // The answers follow, see pollLines
	}
	var lines []string
	if msg.Media != nil && msg.Kind == matrix.KindMedia {
		label := o
		label.Split, label.Base = nil, specialStyle
		if msg.Pending {
			label.Base = filteredStyle
		}
		if body = msg.Media.Caption; body != "" {
			label.Suffix = nil
		}
		lines = append(format.Text(mediaLabel(msg.Media), label), m.artLines(msg.Media, width)...)
		if body == "" {
			return lines
		}
	}
	if msg.HTML != "" && msg.Kind != matrix.KindRedacted && msg.Kind != matrix.KindEncrypted {
		if rendered, ok := format.HTML(msg.HTML, o); ok {
			return append(lines, rendered...)
		}
	}
	return append(lines, format.Text(body, o)...)
}

// artLines is the preview of an attachment: an empty box while it loads, and
// nothing when there is none.
func (m model) artLines(media *matrix.Media, width int) []string {
	if !imagesOn() || !media.HasPreview() {
		return nil
	}
	w, h := m.art.size(media, width)
	a, ok := m.art.art[artKey{media.URL, w, h}]
	if ok && !a.loading {
		return a.lines
	}
	lines := make([]string, h)
	lines[0] = subtleStyle.Render("loading...")
	return lines
}
