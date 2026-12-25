package matrix

import (
	"context"
	"errors"
	"iter"
	"maps"
	"slices"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// Threads. The replies stay in the room timeline buffer, in the order they
// arrived; Timeline hides them and Thread picks them out. Replies older than
// the buffer are loaded into roomData.threads.

// messages iterates over every loaded message of the room. Caller holds c.mu.
func (r *roomData) messages() iter.Seq[*Message] {
	return func(yield func(*Message) bool) {
		for i := range r.Timeline {
			if !yield(&r.Timeline[i]) {
				return
			}
		}
		for _, msgs := range r.threads {
			for i := range msgs {
				if !yield(&msgs[i]) {
					return
				}
			}
		}
	}
}

// relate reads the reply and thread relation of an event.
func (m *Message) relate(rel *event.RelatesTo) {
	m.ReplyTo = rel.GetNonFallbackReplyTo().String()
	m.ThreadRoot = rel.GetThreadParent().String()
}

// bundledThread reads the thread summary the server attached to a root.
func (c *Client) bundledThread(r *roomData, msg *Message, evt *event.Event) {
	thread := evt.Unsigned.Relations.GetThread()
	if thread.GetCount() == 0 {
		return
	}
	msg.ThreadCount = thread.Count
	latest := thread.LatestEvent
	if latest == nil {
		return
	}
	msg.ThreadLatest = latest.ID.String()
	latest.RoomID = r.ID
	parse(latest)
	if latest.Type == event.EventEncrypted && c.mach != nil {
		if decrypted, err := c.mach.DecryptMegolmEvent(context.Background(), latest); err == nil {
			latest = decrypted
		}
	}
	if latest.Type == event.EventMessage || latest.Type == event.EventUnstablePollStart {
		if last, ok := c.convert(r, latest); ok {
			msg.ThreadLast = &last
		}
	}
}

// countReply adds a new thread reply to the summary of its root, unless the
// summary came later than the reply and has it already.
// ponytail: only checks the newest reply of the summary; two replies that
// overtake their own sync count twice until the thread is opened.
func (r *roomData) countReply(msg Message) {
	if msg.ThreadRoot == "" || msg.Kind == KindRedacted {
		return
	}
	if root := r.find(msg.ThreadRoot); root != nil && msg.ID != root.ThreadLatest {
		root.ThreadCount++
	}
}

// takeThreadMessage moves a message that a loaded thread already has into
// the timeline buffer, with the reactions and edits it collected there.
func (r *roomData) takeThreadMessage(msg Message) Message {
	for root, msgs := range r.threads {
		if i := slices.IndexFunc(msgs, func(m Message) bool { return m.ID == msg.ID }); i >= 0 {
			msg = msgs[i]
			r.threads[root] = slices.Delete(msgs, i, i+1)
		}
	}
	return msg
}

// lastInThread is the newest sent message of a thread, or its root.
func (c *Client) lastInThread(roomID id.RoomID, root string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	last := root
	if r := c.rooms[roomID]; r != nil {
		for _, m := range r.thread(root) {
			if !m.Pending && m.Kind != KindRedacted {
				last = m.ID
			}
		}
	}
	return last
}

// thread lists the loaded messages of a thread by time, the root first.
// Caller holds c.mu.
func (r *roomData) thread(root string) []Message {
	var out []Message
	for m := range r.messages() {
		if m.ThreadRoot == root || m.ID == root {
			out = append(out, *m)
		}
	}
	slices.SortStableFunc(out, func(a, b Message) int {
		if a.ID == root || b.ID == root {
			if a.ID == root {
				return -1
			}
			return 1
		}
		return a.Time.Compare(b.Time)
	})
	return out
}

// show prepares a copy of a message for the UI. Caller holds c.mu.
func (c *Client) show(r *roomData, m Message) Message {
	// Names resolve late: member state can arrive after the message
	sender := id.UserID(m.Sender)
	m.SenderName, m.Avatar = r.displayName(sender), r.Avatars[sender]
	m.Body = clean(m.Body)
	if m.Pills != nil {
		m.Pills = slices.Clone(m.Pills)
		for i := range m.Pills {
			m.Pills[i] = clean(m.Pills[i])
		}
	}
	if m.Media != nil {
		media := *m.Media
		media.Name, media.Caption = OneLine(media.Name), clean(media.Caption)
		m.Media = &media
	}
	if m.Poll != nil {
		m.Poll = m.Poll.show()
		maps.DeleteFunc(m.Poll.Votes, func(user string, _ PollVote) bool { return c.ignored[id.UserID(user)] })
	}
	if m.ThreadLast != nil {
		last := c.show(r, *m.ThreadLast)
		m.ThreadLast = &last
	}
	// Sync changes reactions in place while the UI renders the copy
	if rs := m.Reactions; rs != nil {
		m.Reactions = make([]Reaction, 0, len(rs))
		for _, re := range rs {
			evts := maps.Clone(re.Events)
			maps.DeleteFunc(evts, func(_, sender string) bool { return c.ignored[id.UserID(sender)] })
			if len(evts) > 0 {
				m.Reactions = append(m.Reactions, Reaction{Key: OneLine(re.Key), Events: evts})
			}
		}
	}
	return m
}

// Timeline returns a copy of the buffered messages of a room, oldest first.
// Of each thread it only shows the root with a summary and, unless that is
// the line right above, the newest reply as a note.
func (c *Client) Timeline(roomID string) []Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.rooms[id.RoomID(roomID)]
	if !ok {
		return nil
	}
	count, hidden := make(map[string]int), make(map[string]int)
	newest := make(map[string]*Message)
	for m := range r.messages() {
		if m.ThreadRoot == "" || m.Kind == KindRedacted {
			continue
		}
		if c.hides(m) {
			hidden[m.ThreadRoot]++
			continue
		}
		count[m.ThreadRoot]++
		if last := newest[m.ThreadRoot]; last == nil || !m.Time.Before(last.Time) {
			newest[m.ThreadRoot] = m
		}
	}

	msgs := make([]Message, 0, len(r.Timeline))
	for _, m := range r.Timeline {
		if c.hides(&m) {
			continue
		}
		if m.ThreadRoot != "" {
			last := newest[m.ThreadRoot]
			if last == nil || last.ID != m.ID || len(msgs) > 0 && msgs[len(msgs)-1].ID == m.ThreadRoot {
				continue
			}
			m.ThreadNote = true
		} else {
			m.ThreadCount = max(m.ThreadCount-hidden[m.ID], count[m.ID])
			if m.ThreadLast != nil && c.hides(m.ThreadLast) {
				m.ThreadLast = nil
			}
			if last := newest[m.ID]; last != nil && (m.ThreadLast == nil || !last.Time.Before(m.ThreadLast.Time)) {
				m.ThreadLast = last
			}
		}
		msgs = append(msgs, c.show(r, m))
	}
	if n := len(msgs); n > 0 {
		msgs[n-1].SeenBy = c.seenBy(r, msgs[n-1])
	}
	return msgs
}

// Thread returns a copy of the loaded messages of a thread, the root first.
func (c *Client) Thread(roomID, root string) []Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.rooms[id.RoomID(roomID)]
	if !ok {
		return nil
	}
	msgs := slices.DeleteFunc(r.thread(root), func(m Message) bool { return c.hides(&m) })
	for i := range msgs {
		msgs[i] = c.show(r, msgs[i])
		msgs[i].ThreadCount = 0 // No summary inside the thread itself
	}
	return msgs
}

// NewestEvent is the newest message the read marker can move to, thread
// replies included, or "".
func (c *Client) NewestEvent(roomID string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if r := c.rooms[id.RoomID(roomID)]; r != nil {
		return r.newest()
	}
	return ""
}

func (r *roomData) newest() string {
	for _, m := range slices.Backward(r.Timeline) {
		if !m.Pending {
			return m.ID
		}
	}
	return ""
}

// receive decrypts and converts one event. ok is false for relations and
// for events that are not shown. Caller holds c.mu.
func (c *Client) receive(r *roomData, evt *event.Event) (*event.Event, Message, bool) {
	evt.RoomID = r.ID
	parse(evt)
	var utdErr error
	if evt.Type == event.EventEncrypted {
		evt, utdErr = c.decrypt(r, evt)
	}
	if isRelation(evt) {
		return evt, Message{}, false
	}
	msg, ok := c.convert(r, evt)
	if utdErr != nil {
		msg.Body = utdBody(utdErr)
	}
	return evt, msg, ok
}

// FetchMessage returns one message of a joined room, from the server when it
// is not loaded.
func (c *Client) FetchMessage(ctx context.Context, roomID, eventID string) (Message, error) {
	rid := id.RoomID(roomID)
	c.mu.Lock()
	r := c.rooms[rid]
	if r == nil || r.Left {
		c.mu.Unlock()
		return Message{}, errors.New("not in this room anymore")
	}
	if msg := r.find(eventID); msg != nil {
		defer c.mu.Unlock()
		if c.hides(msg) {
			return Message{}, errIgnored
		}
		return c.show(r, *msg), nil
	}
	c.mu.Unlock()

	evt, err := c.cli.GetEvent(ctx, rid, id.EventID(eventID))
	if err != nil {
		return Message{}, err
	}
	evts := []*event.Event{evt}
	edit := evt.Unsigned.Relations.GetLatestEdit()
	if edit != nil {
		evts = append(evts, edit)
	}
	c.fetchSenderDevices(ctx, rid, evts)

	c.mu.Lock()
	defer c.mu.Unlock()
	_, msg, ok := c.receive(r, evt)
	if !ok {
		return Message{}, errors.New("this event is not a message")
	}
	if c.hides(&msg) {
		return Message{}, errIgnored
	}
	if edit != nil && edit.Sender == evt.Sender && msg.Kind != KindRedacted && msg.Kind != KindEncrypted {
		edit, _, _ = c.receive(r, edit)
		if content := edit.Content.AsMessage(); content.NewContent != nil {
			fillContent(&msg, content.NewContent)
			msg.Edited, msg.EditedAt = true, time.UnixMilli(edit.Timestamp)
		}
	}
	return c.show(r, msg), nil
}

// Pages of a thread to load: 1000 events, reactions and edits included.
const threadPages = 10

// LoadThread fetches a whole thread and its root.
func (c *Client) LoadThread(ctx context.Context, roomID, root string) error {
	rid := id.RoomID(roomID)
	c.mu.Lock()
	r := c.rooms[rid]
	known := r != nil && r.find(root) != nil
	c.mu.Unlock()
	if r == nil {
		return nil // Left meanwhile
	}

	var evts []*event.Event // Newest first
	req := &mautrix.ReqGetRelations{Limit: 100, Recurse: true}
	complete := false
	for range threadPages {
		resp, err := c.cli.GetRelations(ctx, rid, id.EventID(root), req)
		if err != nil {
			return err
		}
		evts = append(evts, resp.Chunk...)
		if resp.NextBatch == "" || len(resp.Chunk) == 0 {
			complete = true
			break
		}
		req.From = resp.NextBatch
	}
	if !known {
		evt, err := c.cli.GetEvent(ctx, rid, id.EventID(root))
		if err != nil {
			return err
		}
		if edit := evt.Unsigned.Relations.GetLatestEdit(); edit != nil {
			evts = append(evts, edit)
		}
		evts = append(evts, evt)
	}
	c.fetchSenderDevices(ctx, rid, evts)

	c.mu.Lock()
	defer c.mu.Unlock()
	if r.threads == nil {
		r.threads = make(map[string][]Message)
	}
	var relations []*event.Event
	for _, evt := range slices.Backward(evts) {
		evt, msg, ok := c.receive(r, evt)
		switch {
		case isRelation(evt):
			relations = append(relations, evt)
		case ok && r.find(msg.ID) == nil && (msg.ID == root || msg.ThreadRoot == root):
			r.threads[root] = append(r.threads[root], msg)
		}
	}
	c.applyRelations(r, relations)
	c.retryPending(r)
	if msg := r.find(root); msg != nil && complete {
		msg.ThreadCount = 0
		for _, m := range r.thread(root) {
			if m.ID != root && !m.Pending && m.Kind != KindRedacted {
				msg.ThreadCount++
			}
		}
	}
	c.changed[roomID] = true
	c.emit()
	return nil
}
