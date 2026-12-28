package ui

import (
	"cmp"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/MattiaPun/MxTUI/internal/config"
	"github.com/MattiaPun/MxTUI/internal/format"
	"github.com/MattiaPun/MxTUI/internal/matrix"
)

// The timeline cursor is a message ID, so it stays on its message while
// new messages arrive or history loads. Empty follows the newest message.

func indexOf(msgs []matrix.Message, eventID string) int {
	for i := range msgs {
		if msgs[i].ID == eventID {
			return i
		}
	}
	return -1
}

// cursorIndex is the selected message, -1 for an empty timeline.
func (m model) cursorIndex() int {
	if i := indexOf(m.timeline, m.cursorMsg); i >= 0 {
		return i
	}
	return len(m.timeline) - 1
}

func (m model) selectedMessage() *matrix.Message {
	if i := m.cursorIndex(); i >= 0 {
		return &m.timeline[i]
	}
	return nil
}

// selectedRange spans the visual selection, or just the cursor.
func (m model) selectedRange() (int, int) {
	cur := m.cursorIndex()
	if m.anchor == "" {
		return cur, cur
	}
	a := indexOf(m.timeline, m.anchor)
	if a < 0 {
		a = cur
	}
	return min(a, cur), max(a, cur)
}

func (m *model) setCursor(i int) {
	if len(m.timeline) == 0 {
		return
	}
	i = clamp(i, 0, len(m.timeline)-1)
	m.cursorMsg = m.timeline[i].ID
	if i == len(m.timeline)-1 && m.anchor == "" {
		m.cursorMsg = "" // Back at the bottom: follow new messages
	}
}

// scrollToCursor scrolls just enough to show the whole selected message.
func (m *model) scrollToCursor() {
	cur := m.cursorIndex()
	_, owner := m.timelineRows()
	first, last := -1, -1
	for i, o := range owner {
		if o == cur {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 {
		return
	}
	height := m.timelineBodyHeight()
	end := len(owner) - m.scroll // Exclusive end of the visible lines
	if last >= end {
		m.scroll = len(owner) - last - 1
	} else if first < end-height {
		m.scroll = len(owner) - first - height
	}
	m.scroll = clamp(m.scroll, 0, len(owner)-height)
}

// cursorToView moves the cursor onto the screen after a page scroll.
func (m *model) cursorToView() {
	_, owner := m.timelineRows()
	end := len(owner) - m.scroll
	start := max(end-m.timelineBodyHeight(), 0)
	cur := m.cursorIndex()
	for i := start; i < end && i < len(owner); i++ {
		if owner[i] == cur {
			return
		}
	}
	for i := end - 1; i >= start && i >= 0 && i < len(owner); i-- {
		if owner[i] >= 0 {
			m.setCursor(owner[i])
			return
		}
	}
}

// canRelate reports whether a message can get replies, reactions or edits.
func canRelate(msg *matrix.Message) bool {
	return !msg.Pending && msg.Kind != matrix.KindState && msg.Kind != matrix.KindRedacted
}

// hasThread reports whether enter on a message opens a thread.
func hasThread(msg *matrix.Message) bool { return msg.ThreadNote || msg.ThreadCount > 0 }

// threadOf is the root of the thread a message is in, or can start.
func threadOf(msg *matrix.Message) string { return cmp.Or(msg.ThreadRoot, msg.ID) }

// messageKeys handles the actions on the selected message. ok is false for
// keys that are not message actions.
func (m model) messageKeys(key string) (tea.Model, tea.Cmd, bool) {
	kb := config.AppConfig.Keybinds
	msg := m.selectedMessage()

	switch {
	case keyMatches(key, kb.Messages.UploadFile) && m.openRoom != "":
		return m, m.rs.ask(promptUpload, m.openRoom, ""), true
	case keyMatches(key, kb.Messages.PasteImage) && m.openRoom != "":
		return m, m.pasteImageCmd(), true
	case keyMatches(key, kb.Messages.PinnedMessages):
		return m, m.openPinned(), true
	case keyMatches(key, kb.Messages.Compose):
		return m, m.focusComposer(), true
	case keyMatches(key, kb.Messages.ToggleSelection):
		if m.anchor != "" {
			m.anchor = ""
		} else if msg != nil {
			m.anchor = msg.ID
		}
		return m, nil, true
	case keyMatches(key, kb.Messages.Copy):
		lo, hi := m.selectedRange()
		if lo < 0 {
			return m, nil, true
		}
		m.anchor = ""
		if lo == hi {
			return m, copyCmd(m.timeline[lo].Body, "message"), true
		}
		var lines []string
		for _, s := range m.timeline[lo : hi+1] {
			lines = append(lines, "["+s.Time.Format(config.AppConfig.App.TimestampFormat)+"] "+s.SenderName+": "+s.Body)
		}
		return m, copyCmd(strings.Join(lines, "\n"), "messages"), true
	case keyMatches(key, kb.Messages.CopyLink):
		if msg == nil || msg.Pending {
			return m, nil, true
		}
		return m, copyCmd(matrix.EventLink(m.openRoom, msg.ID), "link"), true
	}

	if keyMatches(key, kb.Messages.GoToReply) {
		if msg == nil || msg.ReplyTo == "" {
			m.status = "this message is not a reply"
			return m, nil, true
		}
		return m, m.jumpToEvent(m.openRoom, msg.ReplyTo), true
	}

	if keyMatches(key, kb.Messages.WhoReacted) {
		if msg == nil || len(msg.Reactions) == 0 {
			m.status = "no reactions on this message"
			return m, nil, true
		}
		m.rs.open(ropReactions, m.openRoom)
		m.rs.user, m.rs.idx = msg.ID, 0
		return m, nil, true
	}

	if keyMatches(key, kb.Messages.Forward) {
		return m, m.openForward(msg), true
	}

	selectKey := keyMatches(key, kb.Navigation.Select)
	if msg != nil && msg.Media != nil && msg.Kind == matrix.KindMedia {
		open := keyMatches(key, kb.Messages.OpenMedia) || selectKey && !hasThread(msg)
		if open || keyMatches(key, kb.Messages.SaveMedia) {
			if msg.Media.URL == "" {
				m.status = "the file is still uploading"
				return m, nil, true
			}
			m.status = "downloading " + msg.Media.Name + "..."
			if open {
				return m, openMediaCmd(m.client, msg.Media), true
			}
			return m, saveMediaCmd(m.client, msg.Media), true
		}
	} else if keyMatches(key, kb.Messages.OpenMedia) {
		return m, m.openLinks(msg), true
	} else if keyMatches(key, kb.Messages.SaveMedia) {
		m.status = "no file in this message"
		return m, nil, true
	}
	if msg != nil && selectKey && msg.Poll != nil && !msg.ThreadNote {
		m.openPoll(msg)
		return m, nil, true
	}
	if msg != nil && selectKey && format.HasSpoiler(msg.HTML) {
		m.revealed[msg.ID] = !m.revealed[msg.ID]
		return m, nil, true
	}
	if msg != nil && (keyMatches(key, kb.Messages.OpenThread) || selectKey && hasThread(msg)) {
		if m.inThread || !canRelate(msg) && !hasThread(msg) {
			return m, nil, true
		}
		return m, m.openThread(threadOf(msg)), true
	}

	if msg == nil || !canRelate(msg) {
		return m, nil, keyMatches(key, kb.Messages.Reply) || keyMatches(key, kb.Messages.Edit) ||
			keyMatches(key, kb.Messages.Delete) || keyMatches(key, kb.Messages.React) || keyMatches(key, kb.Messages.Report) || keyMatches(key, kb.Messages.Pin)
	}
	if moved(m.openRoomData()) && (keyMatches(key, kb.Messages.Reply) || keyMatches(key, kb.Messages.Edit)) {
		return m, m.focusComposer(), true // Before a draft starts here
	}
	mine := m.client != nil && msg.Sender == m.client.UserID()

	switch {
	case keyMatches(key, kb.Messages.Reply):
		if msg.ThreadNote { // The answer belongs in the thread too
			id := msg.ID
			load := m.openThread(threadOf(msg))
			m.startReply(id)
			return m, tea.Batch(load, m.focusComposer()), true
		}
		m.startReply(msg.ID)
		return m, m.focusComposer(), true
	case keyMatches(key, kb.Messages.Edit):
		if !mine || (msg.Kind != matrix.KindText && msg.Kind != matrix.KindEmote) {
			m.status = "only your own text messages can be edited"
			return m, nil, true
		}
		m.startEdit(msg)
		return m, m.focusComposer(), true
	case keyMatches(key, kb.Messages.Pin):
		return m, m.togglePin(msg.ID), true
	case keyMatches(key, kb.Messages.Delete):
		m.confirmDelete = msg.ID
		return m, nil, true
	case keyMatches(key, kb.Messages.Report):
		if mine {
			m.status = "this is your own message"
			return m, nil, true
		}
		return m, m.rs.ask(promptReport, m.openRoom, msg.ID), true
	case keyMatches(key, kb.Messages.React):
		m.reacting, m.reactTarget = true, msg.ID
		m.reactInput.Reset()
		return m, m.reactInput.Focus(), true
	}
	return m, nil, false
}
