package ui

import (
	"github.com/MattiaPun/MxTUI/internal/matrix"
)

// Every room and thread has a draft of its own. The composer holds the one
// of the active pane, m.drafts those of the others until MxTUI quits.

// place is where a message goes: a room, or a thread in it.
type place struct{ room, thread string }

// draft is a message that is not sent, with what it is for.
type draft struct {
	text      string
	replyTo   string // Event ID
	editing   string // Event ID of the own message being edited
	editEmote bool
	next      *draft // Comes back when this one is done

	// The last try to send it, which failed. The server may have it all the
	// same: with the same transaction ID it does not show twice.
	txn, tried string
}

func (d draft) empty() bool {
	return d.text == "" && d.replyTo == "" && d.editing == "" && d.next == nil
}

// waiting counts the drafts after this one.
func (d draft) waiting() int {
	n := 0
	for next := d.next; next != nil; next = next.next {
		n++
	}
	return n
}

// after returns d with last at the end of the line, or last if d is empty.
func (d draft) after(last draft) draft {
	if d.empty() {
		return last
	}
	if d.next != nil {
		last = d.next.after(last)
	}
	d.next = &last
	return d
}

func (m model) place() place { return place{m.openRoom, m.activeThread()} }

// currentDraft is the draft in the composer.
func (m model) currentDraft() draft {
	d := m.draft
	d.text = m.composer.Value()
	return d
}

func (m *model) setDraft(d draft) {
	m.draft = d
	m.undo, m.undoKind = nil, ""
	m.completion = completion{}
	m.emojiPick, m.emojiClosed = 0, false
	m.composer.SetValue(d.text)
}

// changePlace runs f, which opens another room or pane, and changes the
// draft with it.
func (m *model) changePlace(f func()) {
	from := m.place()
	if from.room != "" {
		m.drafts[from] = m.currentDraft()
	}
	f()
	m.setDraft(m.drafts[m.place()])
}

// nextDraft drops the draft in the composer, which is sent or given up.
func (m *model) nextDraft() {
	if m.next == nil {
		m.setDraft(draft{})
		return
	}
	m.setDraft(*m.next)
}

// startEdit puts an own message in the composer. The draft there comes back
// when the edit is done.
func (m *model) startEdit(msg *matrix.Message) {
	if m.editing == msg.ID {
		return // Left halfway: go on
	}
	if m.editing != "" {
		m.nextDraft()
	}
	edit := draft{text: msg.Body, editing: msg.ID, editEmote: msg.Kind == matrix.KindEmote}
	if text, ok := matrix.SpoilerText(msg.HTML); ok {
		edit.text = "/spoiler " + text
	}
	if d := m.currentDraft(); !d.empty() {
		edit.next = &d
	}
	m.setDraft(edit)
}

func (m *model) startReply(eventID string) {
	if m.editing != "" {
		m.nextDraft()
	}
	m.replyTo = eventID
}

// returnDraft gives back a message that could not be sent.
func (m *model) returnDraft(to place, d draft) {
	d.next = nil
	if to == m.place() {
		m.setDraft(m.currentDraft().after(d))
		return
	}
	m.drafts[to] = m.drafts[to].after(d)
}
