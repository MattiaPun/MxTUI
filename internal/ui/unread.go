package ui

import (
	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
)

// The "New messages" line of the open room. It stands where the user stopped
// reading when the room opened or the terminal lost the focus, and stays
// there while the messages below it are read.

// newLine is the index of the first new message in the active pane, or -1.
// Threads have no line.
func (m model) newLine() int {
	if m.readAt == 0 || m.inThread {
		return -1
	}
	for i := range m.timeline {
		msg := &m.timeline[i]
		if msg.Time.UnixMilli() > m.readAt && msg.Kind != matrix.KindState && !msg.Pending &&
			(m.client == nil || msg.Sender != m.client.UserID()) {
			return i
		}
	}
	return -1
}

// followNew runs before a sync update: without a line, what the user sees
// come in is not new. History that does not reach back to where the user
// stopped may still bring the line.
func (m *model) followNew() {
	m.onMain(func() {
		if !m.blurred && len(m.timeline) > 0 && m.timeline[0].Time.UnixMilli() <= m.readAt && m.newLine() < 0 {
			m.readAt = 0
		}
	})
}

// leaveLine moves the line below all that shows: the user looks away.
func (m *model) leaveLine() {
	m.onMain(func() {
		m.keepView(func() {
			m.readAt = 0
			for _, msg := range m.timeline {
				if !msg.Pending {
					m.readAt = max(m.readAt, msg.Time.UnixMilli())
				}
			}
		})
	})
}

// answered removes the line: who writes in the room has read it.
func (m *model) answered() {
	if !m.inThread {
		m.readAt = 0
	}
}
