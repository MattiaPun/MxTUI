package matrix

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

type roomData struct {
	ID         id.RoomID
	ServerName string // Name computed by the server (sliding sync)
	Name       string
	Alias      string
	Topic      string
	Heroes     []id.UserID
	Members    map[id.UserID]string
	MemberSize int
	Encrypted  bool
	Invite     bool
	Left       bool
	IsDirect   *bool // Sliding sync is_dm; nil falls back to m.direct
	Unread     int
	Highlight  int
	Order      int64
	Timeline   []Message
	PrevBatch  string
	UTD        map[id.EventID]*event.Event `json:",omitempty"` // Undecryptable events, retried when their key arrives
}

// roomUpdate is one room's slice of a sync response, from either sync API.
type roomUpdate struct {
	ServerName string
	Heroes     []id.UserID
	heroNames  map[id.UserID]string
	state      []*event.Event
	Timeline   []*event.Event
	limited    bool
	PrevBatch  string
	Unread     *int
	Highlight  *int
	MemberSize *int
	isDM       *bool
}

func (c *Client) room(roomID id.RoomID) *roomData {
	r, ok := c.rooms[roomID]
	if !ok {
		r = &roomData{ID: roomID, Members: make(map[id.UserID]string)}
		c.rooms[roomID] = r
	}
	return r
}

// applyRoom merges one room update. Caller holds c.mu.
func (c *Client) applyRoom(roomID id.RoomID, u roomUpdate) {
	r := c.room(roomID)

	if u.ServerName != "" {
		r.ServerName = u.ServerName
	}
	if len(u.Heroes) > 0 {
		r.Heroes = u.Heroes
	}
	for uid, name := range u.heroNames {
		if name != "" {
			r.Members[uid] = name
		}
	}
	if u.Unread != nil {
		r.Unread = *u.Unread
	}
	if u.Highlight != nil {
		r.Highlight = *u.Highlight
	}
	if u.MemberSize != nil {
		r.MemberSize = *u.MemberSize
	}
	if u.isDM != nil {
		r.IsDirect = u.isDM
	}
	for _, evt := range u.state {
		c.applyState(r, evt)
	}

	// Messages first, then edits and redactions, which may target this batch
	var msgs []Message
	var relations []*event.Event
	for _, evt := range u.Timeline {
		evt.RoomID = roomID
		parse(evt)
		if evt.StateKey != nil {
			c.applyState(r, evt)
		}
		if evt.Timestamp > r.Order {
			r.Order = evt.Timestamp
		}
		var utdErr error
		if evt.Type == event.EventEncrypted {
			evt, utdErr = c.decrypt(r, evt)
		}
		if utdErr == nil && c.mach != nil && isVerification(evt) {
			c.verifyEvents = append(c.verifyEvents, evt)
		}
		if isRelation(evt) {
			relations = append(relations, evt)
		} else if msg, ok := c.convert(r, evt); ok {
			if utdErr != nil {
				msg.Body = utdBody(utdErr)
			}
			msgs = append(msgs, msg)
		}
	}

	if len(msgs) > 0 || u.limited {
		c.changed[roomID.String()] = true
		var replaced bool
		r.Timeline, replaced = mergeTimeline(r.Timeline, msgs, u.limited)
		if replaced || r.PrevBatch == "" {
			r.PrevBatch = u.PrevBatch
		}
	}
	for _, evt := range relations {
		c.applyRelation(r, evt)
	}
}

// mergeTimeline appends new messages. A gap (limited) replaces the buffer,
// unless the new batch overlaps what we already hold.
func mergeTimeline(old, msgs []Message, limited bool) ([]Message, bool) {
	seen := make(map[string]bool, len(old))
	for _, m := range old {
		seen[m.ID] = true
	}
	replaced := limited && len(msgs) > 0 && !seen[msgs[0].ID]
	if replaced {
		old = nil
		seen = map[string]bool{}
	}
	for _, m := range msgs {
		if !seen[m.ID] {
			old = append(old, m)
			seen[m.ID] = true
		}
	}
	// ponytail: no cap, the buffer grows for the session. A cap must also
	// move prevBatch, or back-pagination skips the trimmed messages.
	return old, replaced
}

func parse(evt *event.Event) {
	if evt.Content.Parsed == nil && len(evt.Content.VeryRaw) > 0 {
		if evt.StateKey != nil {
			evt.Type.Class = event.StateEventType
		} else {
			evt.Type.Class = event.MessageEventType
		}
		_ = evt.Content.ParseRaw(evt.Type)
	}
}

func (c *Client) applyState(r *roomData, evt *event.Event) {
	parse(evt)
	switch evt.Type {
	case event.StateRoomName:
		r.Name = evt.Content.AsRoomName().Name
	case event.StateCanonicalAlias:
		r.Alias = evt.Content.AsCanonicalAlias().Alias.String()
	case event.StateTopic:
		r.Topic = evt.Content.AsTopic().Topic
	case event.StateEncryption:
		r.Encrypted = true
	case event.StateMember:
		mem := evt.Content.AsMember()
		uid := id.UserID(evt.GetStateKey())
		if mem.Displayname != "" {
			r.Members[uid] = mem.Displayname
		}
		if uid == c.cli.UserID {
			r.Invite = mem.Membership == event.MembershipInvite
			r.Left = mem.Membership == event.MembershipLeave || mem.Membership == event.MembershipBan
		}
	}
}

// isRelation reports events that change another event instead of showing as
// their own line. Reactions are dropped until phase 2 aggregates them.
func isRelation(evt *event.Event) bool {
	switch evt.Type {
	case event.EventReaction, event.EventRedaction:
		return true
	case event.EventMessage:
		content, ok := evt.Content.Parsed.(*event.MessageEventContent)
		return ok && content.RelatesTo != nil && content.RelatesTo.Type == event.RelReplace
	}
	return false
}

// applyRelation applies an edit or redaction to the buffered timeline.
func (c *Client) applyRelation(r *roomData, evt *event.Event) {
	switch evt.Type {
	case event.EventRedaction:
		target := evt.Redacts
		if target == "" {
			target = evt.Content.AsRedaction().Redacts
		}
		for i := range r.Timeline {
			if r.Timeline[i].ID == target.String() {
				r.Timeline[i].Kind = KindRedacted
				r.Timeline[i].Body = "message deleted"
				c.changed[r.ID.String()] = true
			}
		}
	case event.EventMessage:
		content := evt.Content.AsMessage()
		if content.NewContent == nil {
			return
		}
		for i := range r.Timeline {
			if r.Timeline[i].ID == content.RelatesTo.EventID.String() && r.Timeline[i].Sender == evt.Sender.String() && r.Timeline[i].Kind != KindRedacted {
				r.Timeline[i].Body = content.NewContent.Body
				r.Timeline[i].Edited = true
				c.changed[r.ID.String()] = true
			}
		}
	}
}

func (r *roomData) displayName(uid id.UserID) string {
	if name := r.Members[uid]; name != "" {
		return name
	}
	local, _, _ := uid.Parse()
	if local == "" {
		return uid.String()
	}
	return local
}

// convert turns a timeline event into a Message. Unknown types are skipped.
func (c *Client) convert(r *roomData, evt *event.Event) (Message, bool) {
	msg := Message{
		ID:         evt.ID.String(),
		Sender:     evt.Sender.String(),
		SenderName: r.displayName(evt.Sender),
		Time:       time.UnixMilli(evt.Timestamp),
	}

	if evt.Unsigned.RedactedBecause != nil {
		msg.Kind, msg.Body = KindRedacted, "message deleted"
		return msg, true
	}
	if evt.Mautrix.WasEncrypted {
		msg.Shield = shieldFor(evt.Mautrix.TrustState)
		if evt.Mautrix.TrustSource != nil {
			msg.DeviceID = evt.Mautrix.TrustSource.DeviceID.String()
		}
	} else if r.Encrypted && (evt.Type == event.EventMessage || evt.Type == event.EventSticker) {
		msg.Shield = ShieldUnencrypted
	}

	switch evt.Type {
	case event.EventMessage:
		content := evt.Content.AsMessage()
		content.RemoveReplyFallback()
		msg.Body = content.Body
		switch content.MsgType {
		case event.MsgNotice:
			msg.Kind = KindNotice
		case event.MsgEmote:
			msg.Kind = KindEmote
		case event.MsgVerificationRequest:
			msg.Kind, msg.Body = KindState, msg.SenderName+" sent a verification request"
		case event.MsgImage, event.MsgFile, event.MsgVideo, event.MsgAudio:
			msg.Kind = KindMedia
			msg.Body = fmt.Sprintf("[%s] %s", strings.TrimPrefix(string(content.MsgType), "m."), content.Body)
		default:
			msg.Kind = KindText
		}
		if len(evt.Content.VeryRaw) <= 2 {
			msg.Kind, msg.Body = KindRedacted, "message deleted"
		}
	case event.EventSticker:
		msg.Kind, msg.Body = KindMedia, "[sticker] "+evt.Content.AsMessage().Body
	case event.EventEncrypted:
		msg.Kind, msg.Body = KindEncrypted, "Unable to decrypt"
	case event.StateMember:
		msg.Kind = KindState
		msg.Body = memberChange(r, evt)
		if msg.Body == "" {
			return msg, false
		}
	case event.StateTopic:
		msg.Kind, msg.Body = KindState, fmt.Sprintf("%s changed the topic to %q", msg.SenderName, evt.Content.AsTopic().Topic)
	case event.StateRoomName:
		msg.Kind, msg.Body = KindState, fmt.Sprintf("%s changed the room name to %q", msg.SenderName, evt.Content.AsRoomName().Name)
	case event.StateEncryption:
		msg.Kind, msg.Body = KindState, msg.SenderName+" enabled end-to-end encryption"
	case event.StateCreate:
		msg.Kind, msg.Body = KindState, msg.SenderName+" created the room"
	default:
		return msg, false
	}
	return msg, true
}

func memberChange(r *roomData, evt *event.Event) string {
	mem := evt.Content.AsMember()
	target := id.UserID(evt.GetStateKey())
	name := mem.Displayname
	if name == "" {
		name = r.displayName(target)
	}

	var prev event.Membership
	if evt.Unsigned.PrevContent != nil {
		_ = evt.Unsigned.PrevContent.ParseRaw(event.StateMember)
		prev = evt.Unsigned.PrevContent.AsMember().Membership
	}

	switch mem.Membership {
	case event.MembershipJoin:
		if prev == event.MembershipJoin {
			return "" // Profile change, not worth a line
		}
		return name + " joined"
	case event.MembershipLeave:
		if evt.Sender != target {
			return fmt.Sprintf("%s removed %s", r.displayName(evt.Sender), name)
		}
		return name + " left"
	case event.MembershipInvite:
		return fmt.Sprintf("%s invited %s", r.displayName(evt.Sender), name)
	case event.MembershipBan:
		return fmt.Sprintf("%s banned %s", r.displayName(evt.Sender), name)
	}
	return ""
}

func (r *roomData) computeName(me id.UserID) string {
	switch {
	case r.Name != "":
		return r.Name
	case r.ServerName != "":
		return r.ServerName
	case r.Alias != "":
		return r.Alias
	}
	var names []string
	for _, h := range r.Heroes {
		if h != me {
			names = append(names, r.displayName(h))
		}
	}
	if len(names) > 0 {
		return strings.Join(names, ", ")
	}
	return "Empty room"
}

// snapshot returns the room list sorted by activity. Caller holds c.mu.
func (c *Client) snapshot() []Room {
	rooms := make([]Room, 0, len(c.rooms))
	for _, r := range c.rooms {
		if r.Left {
			continue
		}
		isDirect := c.direct[r.ID]
		if r.IsDirect != nil {
			isDirect = *r.IsDirect
		}
		rooms = append(rooms, Room{
			ID:         r.ID.String(),
			Name:       r.computeName(c.cli.UserID),
			Topic:      r.Topic,
			Alias:      r.Alias,
			Unread:     r.Unread,
			Highlight:  r.Highlight,
			IsDirect:   isDirect,
			Encrypted:  r.Encrypted,
			Invite:     r.Invite,
			Order:      r.Order,
			MemberSize: r.MemberSize,
		})
	}
	sort.SliceStable(rooms, func(i, j int) bool {
		if rooms[i].Invite != rooms[j].Invite {
			return rooms[i].Invite
		}
		return rooms[i].Order > rooms[j].Order
	})
	return rooms
}

// emit wakes the forwarder. Caller holds c.mu. Bursts coalesce into one
// UpdateMsg, and the sync loop never blocks on the UI.
func (c *Client) emit() {
	c.dirty = true
	select {
	case c.notify <- struct{}{}:
	default:
	}
}

// forward delivers coalesced updates to the UI until ctx ends.
func (c *Client) forward(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.notify:
		}
		c.mu.Lock()
		msg := UpdateMsg{Rooms: c.snapshot(), Changed: c.changed, Mode: c.mode, Err: c.lastErr}
		if msg.Err == "" {
			msg.Err = c.cryptoErr
		}
		c.changed = make(map[string]bool)
		c.mu.Unlock()
		c.send(msg)
	}
}

func (c *Client) setMode(mode, errText string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.mode == mode && c.lastErr == errText {
		return
	}
	c.mode, c.lastErr = mode, errText
	c.emit()
}

// Timeline returns a copy of the buffered messages of a room, oldest first.
func (c *Client) Timeline(roomID string) []Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.rooms[id.RoomID(roomID)]
	if !ok {
		return nil
	}
	msgs := append([]Message(nil), r.Timeline...)
	// Names resolve late: member state can arrive after the message
	for i := range msgs {
		msgs[i].SenderName = r.displayName(id.UserID(msgs[i].Sender))
	}
	return msgs
}

// Paginate loads older messages into the room buffer. Returns false when the
// start of the room is reached.
func (c *Client) Paginate(ctx context.Context, roomID string) (bool, error) {
	c.mu.Lock()
	r := c.room(id.RoomID(roomID))
	from := r.PrevBatch
	c.mu.Unlock()

	resp, err := c.cli.Messages(ctx, r.ID, from, "", mautrix.DirectionBackward, &mautrix.FilterPart{LazyLoadMembers: true}, 50)
	if err != nil {
		return true, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	for _, evt := range resp.State {
		c.applyState(r, evt)
	}

	var older []Message
	for i := len(resp.Chunk) - 1; i >= 0; i-- { // Chunk is newest first
		evt := resp.Chunk[i]
		evt.RoomID = r.ID
		parse(evt)
		var utdErr error
		if evt.Type == event.EventEncrypted {
			evt, utdErr = c.decrypt(r, evt)
		}
		if isRelation(evt) {
			continue // ponytail: edits older than the buffer are not applied, phase 2 aggregates them
		}
		if msg, ok := c.convert(r, evt); ok {
			if utdErr != nil {
				msg.Body = utdBody(utdErr)
			}
			older = append(older, msg)
		}
	}

	seen := make(map[string]bool, len(r.Timeline))
	for _, m := range r.Timeline {
		seen[m.ID] = true
	}
	// A token from a restored state may point at or after the buffer: only
	// messages older than the buffer belong in front of it.
	var first time.Time
	if len(r.Timeline) > 0 {
		first = r.Timeline[0].Time
	}
	merged := make([]Message, 0, len(older)+len(r.Timeline))
	for _, m := range older {
		if !seen[m.ID] && (first.IsZero() || !m.Time.After(first)) {
			merged = append(merged, m)
		}
	}
	r.Timeline = append(merged, r.Timeline...)
	r.PrevBatch = resp.End
	c.changed[roomID] = true
	c.emit()

	return resp.End != "", nil
}
