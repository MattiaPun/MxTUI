package ui

import (
	"context"

	tea "charm.land/bubbletea/v2"
	"github.com/MattiaPun/MxTUI/internal/matrix"
)

// pane is a list of messages with a cursor: the room or a thread in it. The
// model embeds the active one, which gets the keys and the composer; other
// is the one behind or beside it.
type pane struct {
	timeline  []matrix.Message
	cursorMsg string // Selected message ID; empty follows the newest message
	anchor    string // Visual selection start; empty when off
	scroll    int    // Lines scrolled up from the bottom
}

// loaded finds a message in the room or the thread: a popup may be about one
// that only the pane behind has, after a shrinking window hid it.
func (m model) loaded(id string) *matrix.Message {
	for _, msgs := range [][]matrix.Message{m.timeline, m.other.timeline} {
		if i := indexOf(msgs, id); i >= 0 {
			return &msgs[i]
		}
	}
	return nil
}

type threadMsg struct {
	room, root string
	err        error
}

func loadThreadCmd(client *matrix.Client, room, root string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		return threadMsg{room: room, root: root, err: client.LoadThread(ctx, room, root)}
	}
}

func (m *model) swapPane() {
	m.pane, m.other = m.other, m.pane
	m.inThread = !m.inThread
}

// setPane makes the thread or the room the active pane.
func (m *model) setPane(thread bool) {
	if m.inThread != thread {
		m.changePlace(m.swapPane)
	}
}

// onMain runs f with the room as the active pane.
func (m *model) onMain(f func()) {
	if !m.inThread {
		f()
		return
	}
	m.swapPane()
	f()
	m.swapPane()
}

// openThread shows a thread of the open room and makes it active.
func (m *model) openThread(root string) tea.Cmd {
	if m.client == nil || m.openRoom == "" || root == "" {
		return nil
	}
	if m.threadRoot != root {
		m.closeThread()
		m.threadRoot, m.threadLoading = root, true
		m.setPane(true)
		m.timeline = m.client.Thread(m.openRoom, root)
	}
	m.setPane(true)
	m.focus = focusTimeline
	m.composer.Blur()
	m.composer.SetWidth(m.composerWidth())
	return loadThreadCmd(m.client, m.openRoom, root)
}

func (m *model) closeThread() {
	m.setPane(false)
	m.other, m.threadRoot, m.threadLoading = pane{}, "", false
	m.composer.SetWidth(m.composerWidth())
}

func (m *model) handleThread(msg threadMsg) {
	if msg.room != m.openRoom || msg.root != m.threadRoot || m.client == nil {
		return
	}
	m.threadLoading = false
	if msg.err != nil {
		m.status = "thread: " + msg.err.Error()
	}
	m.refreshTimeline()
	if m.inThread && m.cursorMsg != "" {
		m.scrollToCursor()
	}
}

// refreshTimeline reloads the open room and the open thread.
func (m *model) refreshTimeline() {
	m.onMain(func() {
		m.keepView(func() { m.timeline = m.client.Timeline(m.openRoom) })
	})
	if m.threadRoot == "" {
		return
	}
	load := func() {
		m.keepView(func() { m.timeline = m.client.Thread(m.openRoom, m.threadRoot) })
	}
	if m.inThread {
		load()
		return
	}
	m.swapPane()
	load()
	m.swapPane()
}

// keepView changes the lines of the active pane, and when it is scrolled up,
// keeps the message at the bottom of the screen where it is.
func (m *model) keepView(change func()) {
	if m.scroll == 0 {
		change()
		return
	}
	_, owner := m.timelineRows()
	_, end := m.visibleRange(len(owner))
	at := end - 1
	for at >= 0 && owner[at] < 0 {
		at--
	}
	if at < 0 {
		change()
		return
	}
	msgID := m.timeline[owner[at]].ID
	below := lastLine(owner, owner[at]) - (end - 1) // Lines of the message under the screen, negative for spacing

	change()

	_, owner = m.timelineRows()
	if last := lastLine(owner, indexOf(m.timeline, msgID)); last >= 0 {
		m.scroll = len(owner) - 1 - (last - below)
	}
	m.clampScroll(len(owner))
}

// lastLine is the last line of message i, or -1.
func lastLine(owner []int, i int) int {
	for line := len(owner) - 1; line >= 0 && i >= 0; line-- {
		if owner[line] == i {
			return line
		}
	}
	return -1
}

func (m *model) clampScroll(lines int) {
	m.scroll = clamp(m.scroll, 0, lines-m.timelineBodyHeight())
}

// visibleRange is the part of the lines on the screen, end exclusive.
func (m model) visibleRange(lines int) (start, end int) {
	end = clamp(lines-m.scroll, 0, lines)
	return max(end-m.timelineBodyHeight(), 0), end
}

// cycleFocus moves the focus over the panes on the screen.
func (m *model) cycleFocus(delta int) tea.Cmd {
	type stop struct {
		focus  int
		thread bool
	}
	var stops []stop
	if m.railShown() {
		stops = append(stops, stop{focus: focusRail})
	}
	stops = append(stops, stop{focus: focusRooms})
	if m.threadRoot == "" || m.layout().threadW > 0 {
		stops = append(stops, stop{focus: focusTimeline})
	}
	if m.openRoom != "" && !moved(m.openRoomData()) {
		stops = append(stops, stop{focus: focusComposer})
	}
	if m.threadRoot != "" {
		stops = append(stops, stop{focusTimeline, true})
	}
	at := 0
	for i, s := range stops {
		if s.focus == m.focus && (s.focus != focusTimeline || s.thread == m.inThread) {
			at = i
		}
	}
	next := stops[(at+delta+len(stops))%len(stops)]
	switch next.focus {
	case focusComposer:
		return m.focusComposer()
	case focusTimeline:
		m.setPane(next.thread)
	}
	m.focus = next.focus
	return nil
}
