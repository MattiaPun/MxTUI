package matrix

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/format"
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
	Receipts   map[id.UserID]string        // m.read receipts: user -> event ID
	UTD        map[id.EventID]*event.Event `json:",omitempty"` // Undecryptable events, retried when their key arrives

	Space        bool
	Children     map[id.RoomID]bool `json:",omitempty"` // Rooms of a space
	Favourite    bool
	LowPriority  bool
	Power        *event.PowerLevelsEventContent `json:",omitempty"`
	Create       *event.Event                   `json:",omitempty"` // Names the creators
	Pinned       []id.EventID                   `json:",omitempty"` // Oldest pin first
	Inviter      id.UserID
	InviteDirect bool // The invite was for a direct chat
	Avatar       string
	Avatars      map[id.UserID]string `json:",omitempty"` // Of members, mxc URLs
	Mentions     int                  `json:",omitempty"` // Highlights in an encrypted room, which the server cannot count
	MentionAt    int64                `json:",omitempty"` // Time of the newest of them
	LastEvent    id.EventID           `json:",omitempty"` // Newest event sync brought, of any type
	ReadAt       int64                `json:",omitempty"` // Time of our newest read receipt
	Sent         map[string]bool      `json:",omitempty"` // Own messages the server took, but sync did not bring yet

	Marked         bool      `json:",omitempty"` // The user marked it as unread
	Replacement    id.RoomID `json:",omitempty"` // The room this one was upgraded to
	ReplacementVia string    `json:",omitempty"` // A server that knows it

	// Edits, reactions and votes whose target is not loaded yet. Saved: the
	// server does not send them again.
	Pending []*event.Event `json:",omitempty"`

	typing  []id.UserID
	threads map[string][]Message // Loaded thread messages from before Timeline, by root
	late    map[id.EventID]bool  // New undecryptable messages, to judge once readable; true may notify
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
	noNews     bool // The room list window grew: a room or invite in it is not new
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
	_, known := c.rooms[roomID]
	r := c.room(roomID)
	wasInvite, lastOrder := r.Invite, r.Order
	if r.Left {
		lastOrder = 0 // Joined again: what happened meanwhile is not news
	}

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
	if r.Invite && !wasInvite && !u.noNews && !c.ignored[r.Inviter] {
		c.notice(Notice{RoomID: roomID.String(), RoomName: OneLine(r.computeName(c.cli.UserID)),
			Msg: Message{Sender: r.Inviter.String(), SenderName: r.displayName(r.Inviter), Body: "invited you"}})
	}

	// Messages first, then edits and redactions, which may target this batch
	var msgs []Message
	var relations []*event.Event
	gap := u.limited && r.misses(u.Timeline)
	news := r.newsFrom(u.Timeline, lastOrder)
	if !known && c.synced && !u.noNews && r.Unread > 0 {
		// Not loaded before: its newest message brought it into the window.
		// The ones before it may be unread for weeks.
		news = len(u.Timeline) - 1
	}
	for i, evt := range u.Timeline {
		evt.RoomID = roomID
		r.LastEvent = evt.ID
		delete(r.Sent, evt.ID.String())
		parse(evt)
		if evt.StateKey != nil {
			c.applyState(r, evt)
		}
		// A clock that is ahead must not keep the room on top
		r.Order = max(r.Order, min(evt.Timestamp, time.Now().UnixMilli()))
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
			if old := r.find(msg.ID); old != nil {
				old.Time = msg.Time // An echo has the time of our own clock
			} else if i >= news {
				r.countReply(msg)
				if utdErr == nil {
					c.judge(r, evt, msg)
				} else {
					r.keepLate(evt.ID, c.synced)
				}
			}
			msgs = append(msgs, r.takeThreadMessage(msg))
		}
	}

	if len(msgs) > 0 || u.limited {
		c.changed[roomID.String()] = true
		if gap {
			r.Timeline = nil
			c.gaps[roomID.String()] = true
		}
		var older bool
		r.Timeline, older = mergeTimeline(r.Timeline, msgs)
		if gap || r.PrevBatch == "" || older && u.PrevBatch != "" {
			r.PrevBatch = u.PrevBatch
		}
	}
	if len(msgs) > 0 {
		c.retryPending(r)
	}
	c.applyRelations(r, relations)
}

// newsFrom is the index of the first event in a sync batch that is news. A
// room new to us (no lastOrder) brings history, and growing the timeline
// limit sends older events again, up to the last one we know. Timestamps
// only decide for state saved before LastEvent was: clocks differ, and
// messages sent at once are out of order.
func (r *roomData) newsFrom(evts []*event.Event, lastOrder int64) int {
	switch {
	case lastOrder == 0:
		return len(evts)
	case r.LastEvent == "":
		i := slices.IndexFunc(evts, func(evt *event.Event) bool { return evt.Timestamp > lastOrder })
		if i < 0 {
			return len(evts)
		}
		return i
	}
	return slices.IndexFunc(evts, func(evt *event.Event) bool { return evt.ID == r.LastEvent }) + 1
}

// misses reports whether events are missing between the buffer and a
// limited batch: none of it is known. Messages we sent ourselves prove
// nothing, they are in the buffer before sync caught up.
func (r *roomData) misses(batch []*event.Event) bool {
	if len(batch) == 0 || r.LastEvent == "" && len(r.Timeline) == 0 {
		return false
	}
	known := map[string]bool{r.LastEvent.String(): true}
	for _, m := range r.Timeline {
		known[m.ID] = !r.Sent[m.ID]
	}
	return !slices.ContainsFunc(batch, func(evt *event.Event) bool { return known[evt.ID.String()] })
}

// mergeTimeline adds the unknown messages of a batch where they belong:
// after the message before them in the batch, or before the first known one.
// older reports that the batch starts before the buffer.
func mergeTimeline(old, msgs []Message) (merged []Message, older bool) {
	index := make(map[string]int, len(old))
	for i, m := range old {
		index[m.ID] = i
	}
	at := len(old) // If nothing in the batch is known, it is newer
	for _, m := range msgs {
		if i, ok := index[m.ID]; ok {
			at = i
			break
		}
	}
	before := make(map[int][]Message) // By the index in old they go before
	for _, m := range msgs {
		if i, ok := index[m.ID]; ok {
			at = max(at, i+1)
			continue
		}
		older = older || at == 0
		before[at] = append(before[at], m)
	}
	// ponytail: no cap, the buffer grows for the session. A cap must also
	// move prevBatch, or back-pagination skips the trimmed messages.
	merged = old[:0:0]
	for i, m := range old {
		merged = append(append(merged, before[i]...), m)
	}
	return append(merged, before[len(old)]...), older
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
	case event.StateRoomAvatar:
		r.Avatar = string(evt.Content.AsRoomAvatar().URL)
	case event.StateEncryption:
		r.Encrypted = true
	case event.StateCreate:
		r.Space = evt.Content.AsCreate().Type == event.RoomTypeSpace
		r.Create = evt
	case event.StatePowerLevels:
		r.Power = evt.Content.AsPowerLevels()
	case event.StateTombstone:
		if next := evt.Content.AsTombstone().ReplacementRoom; next != r.ID {
			r.Replacement, r.ReplacementVia = next, evt.Sender.Homeserver()
		}
	case event.StatePinnedEvents:
		r.Pinned = evt.Content.AsPinnedEvents().Pinned
	case event.StateSpaceChild:
		child := id.RoomID(evt.GetStateKey())
		if len(evt.Content.AsSpaceChild().Via) == 0 {
			delete(r.Children, child) // Removed from the space
			break
		}
		if r.Children == nil {
			r.Children = make(map[id.RoomID]bool)
		}
		r.Children[child] = true
	case event.StateMember:
		mem := evt.Content.AsMember()
		uid := id.UserID(evt.GetStateKey())
		if _, known := r.Members[uid]; mem.Displayname != "" || !known {
			r.Members[uid] = mem.Displayname // Empty: known member without a name
		}
		if mem.Membership == event.MembershipJoin || mem.Membership == event.MembershipInvite {
			r.setAvatar(uid, string(mem.AvatarURL))
		}
		if uid == c.cli.UserID {
			r.Invite = mem.Membership == event.MembershipInvite
			r.Left = mem.Membership == event.MembershipLeave || mem.Membership == event.MembershipBan
			if r.Invite {
				r.Inviter, r.InviteDirect = evt.Sender, mem.IsDirect
			}
		}
	}
}

// isRelation reports events that change another event instead of showing as
// their own line: reactions, edits, redactions and votes.
func isRelation(evt *event.Event) bool {
	switch evt.Type {
	case event.EventReaction, event.EventRedaction:
		return true
	case event.EventMessage:
		content, ok := evt.Content.Parsed.(*event.MessageEventContent)
		return ok && content.RelatesTo != nil && content.RelatesTo.Type == event.RelReplace
	}
	return isPollRelation(evt)
}

// applyRelations applies edits, reactions and redactions in order, as they
// come in. Edits, reactions and votes whose target is not buffered yet wait in
// r.Pending until sync or back-pagination brings it. Caller holds c.mu.
func (c *Client) applyRelations(r *roomData, evts []*event.Event) {
	for _, evt := range evts {
		// In an encrypted room anyone on the way could have written a vote in
		// the clear. Checked here only: the state file does not keep how an
		// event arrived.
		if r.Encrypted && !evt.Mautrix.WasEncrypted && isPollRelation(evt) {
			continue
		}
		c.applyOrWait(r, evt)
	}
}

// ponytail: Pending is only trimmed in the state file (savedPending);
// relations to messages beyond the start of history stay until then.
func (c *Client) applyOrWait(r *roomData, evt *event.Event) {
	if !c.applyRelation(r, evt) && !slices.ContainsFunc(r.Pending, func(p *event.Event) bool { return p.ID == evt.ID }) {
		r.Pending = append(r.Pending, evt)
	}
}

func (c *Client) retryPending(r *roomData) {
	pending := r.Pending
	r.Pending = nil
	// The end of a poll first: it decides which edits and votes still count
	notEnd := func(evt *event.Event) int {
		if evt.Type.Type == event.EventUnstablePollEnd.Type {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(pending, func(a, b *event.Event) int { return notEnd(a) - notEnd(b) })
	for _, evt := range pending {
		parse(evt) // From the state file
		c.applyOrWait(r, evt)
	}
}

func (r *roomData) find(eventID string) *Message {
	for i := range r.Timeline {
		if r.Timeline[i].ID == eventID {
			return &r.Timeline[i]
		}
	}
	for _, msgs := range r.threads {
		for i := range msgs {
			if msgs[i].ID == eventID {
				return &msgs[i]
			}
		}
	}
	return nil
}

// applyRelation applies one relation. It reports false when an edit or
// reaction targets a message that is not buffered. All of it is idempotent:
// sync may deliver an event twice.
func (c *Client) applyRelation(r *roomData, evt *event.Event) bool {
	if evt.Unsigned.RedactedBecause != nil {
		return true // A redacted edit or reaction has no effect
	}
	if isPollRelation(evt) {
		return c.applyPollRelation(r, evt)
	}
	switch evt.Type {
	case event.EventRedaction:
		target := evt.Redacts
		if target == "" {
			target = evt.Content.AsRedaction().Redacts
		}
		c.redact(r, target.String(), deletedBody(evt))
	case event.EventReaction:
		rel := evt.Content.AsReaction().RelatesTo
		if rel.Type != event.RelAnnotation || rel.Key == "" {
			return true
		}
		msg := r.find(rel.EventID.String())
		if msg == nil {
			return false
		}
		if msg.Kind != KindRedacted {
			addReaction(msg, rel.Key, evt.ID.String(), evt.Sender.String())
			c.changed[r.ID.String()] = true
		}
	case event.EventMessage:
		content := evt.Content.AsMessage()
		if content.NewContent == nil {
			return true
		}
		msg := r.find(content.RelatesTo.EventID.String())
		if msg == nil || msg.Kind == KindEncrypted {
			return false // Decrypting the target would undo the edit: wait for it
		}
		// Pagination brings edits newest first
		at := time.UnixMilli(evt.Timestamp)
		if msg.Sender == evt.Sender.String() && msg.Kind != KindRedacted && msg.Kind != KindPoll && !at.Before(msg.EditedAt) {
			fillContent(msg, content.NewContent)
			msg.Edited, msg.EditedAt = true, at
			c.changed[r.ID.String()] = true
		}
	}
	return true
}

// redact applies a redaction to a message, a reaction or a pending relation.
// body is what stands in for a message.
func (c *Client) redact(r *roomData, target, body string) {
	delete(r.UTD, id.EventID(target)) // Its key arriving later must not bring it back
	if msg := r.find(target); msg != nil {
		if root := r.find(msg.ThreadRoot); root != nil && msg.Kind != KindRedacted {
			root.ThreadCount = max(root.ThreadCount-1, 0)
			if root.ThreadLast != nil && root.ThreadLast.ID == msg.ID {
				root.ThreadLast = nil
			}
		}
		msg.Kind, msg.Body = KindRedacted, body
		msg.Reactions, msg.Pills, msg.ReplyTo, msg.Edited = nil, nil, "", false
		msg.HTML, msg.Media, msg.Poll = "", nil, nil
		c.changed[r.ID.String()] = true
		return
	}
	for msg := range r.messages() {
		if removeReaction(msg, target) || removeVote(msg, target) {
			c.changed[r.ID.String()] = true
			return
		}
	}
	for i, evt := range r.Pending {
		if evt.ID.String() == target {
			r.Pending = append(r.Pending[:i], r.Pending[i+1:]...)
			return
		}
	}
}

const deleted = "message deleted"

// deletedBody stands in for the text of a message, with the reason that the
// redaction gives, if any.
func deletedBody(redaction *event.Event) string {
	parse(redaction)
	if reason := OneLine(redaction.Content.AsRedaction().Reason); reason != "" {
		return deleted + ": " + reason
	}
	return deleted
}

func addReaction(msg *Message, key, eventID, sender string) {
	for i := range msg.Reactions {
		if msg.Reactions[i].Key == key {
			msg.Reactions[i].Events[eventID] = sender
			return
		}
	}
	msg.Reactions = append(msg.Reactions, Reaction{Key: key, Events: map[string]string{eventID: sender}})
}

func removeReaction(msg *Message, eventID string) bool {
	for i, re := range msg.Reactions {
		if _, ok := re.Events[eventID]; !ok {
			continue
		}
		delete(re.Events, eventID)
		if len(re.Events) == 0 {
			msg.Reactions = append(msg.Reactions[:i], msg.Reactions[i+1:]...)
		}
		return true
	}
	return false
}

// pills returns the display names of user mentions in formatted_body.
func pills(content *event.MessageEventContent) []string {
	if content.Format != event.FormatHTML || content.FormattedBody == "" {
		return nil
	}
	var names []string
	parser := &format.HTMLParser{PillConverter: func(name, mxid, _ string, _ format.Context) string {
		if strings.HasPrefix(mxid, "@") && name != "" {
			names = append(names, name)
		}
		return name
	}}
	parser.Parse(content.FormattedBody, format.NewContext(context.Background()))
	return names
}

func (r *roomData) displayName(uid id.UserID) string {
	if name := OneLine(r.Members[uid]); name != "" {
		return name
	}
	local, _, _ := uid.Parse()
	if local == "" {
		return OneLine(uid.String())
	}
	return OneLine(local)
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
		msg.Kind, msg.Body = KindRedacted, deletedBody(evt.Unsigned.RedactedBecause)
		return msg, true
	}
	if evt.Mautrix.WasEncrypted {
		msg.Shield = shieldFor(evt.Mautrix.TrustState)
		// Only a device that really sent it may refresh the shield later
		if evt.Mautrix.TrustSource != nil && evt.Mautrix.TrustState != id.TrustStateDeviceKeyMismatch && !evt.Mautrix.ForwardedKeys {
			msg.DeviceID = evt.Mautrix.TrustSource.DeviceID.String()
		}
	} else if r.Encrypted && (evt.Type == event.EventMessage || evt.Type == event.EventSticker || evt.Type == event.EventUnstablePollStart) {
		msg.Shield = ShieldUnencrypted
	}

	switch evt.Type {
	case event.EventMessage:
		content := evt.Content.AsMessage()
		content.RemoveReplyFallback()
		fillContent(&msg, content)
		msg.relate(content.RelatesTo)
		c.bundledThread(r, &msg, evt)
		if content.MsgType == event.MsgVerificationRequest {
			msg.Kind, msg.Body, msg.HTML = KindState, msg.SenderName+" sent a verification request", ""
		}
		if len(evt.Content.VeryRaw) <= 2 {
			msg.Kind, msg.Body = KindRedacted, deleted
		}
	case event.EventSticker:
		content := evt.Content.AsMessage()
		msg.setMedia("sticker", content)
		msg.relate(content.RelatesTo)
		c.bundledThread(r, &msg, evt)
	case event.EventUnstablePollStart:
		content, ok := evt.Content.Parsed.(*event.PollStartEventContent)
		if !ok {
			return msg, false
		}
		msg.setPoll(content.PollStart)
		msg.relate(content.RelatesTo)
		c.bundledThread(r, &msg, evt)
		if len(evt.Content.VeryRaw) <= 2 {
			msg.Kind, msg.Body, msg.Poll = KindRedacted, "message deleted", nil
		}
	case event.EventEncrypted:
		msg.Kind, msg.Body = KindEncrypted, "Unable to decrypt"
		if content, ok := evt.Content.Parsed.(*event.EncryptedEventContent); ok {
			msg.relate(content.RelatesTo) // Not encrypted: it still belongs in its thread
		}
		c.bundledThread(r, &msg, evt)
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
	case event.StateTombstone:
		msg.Kind, msg.Body = KindState, msg.SenderName+" closed this room"
		if evt.Content.AsTombstone().ReplacementRoom != "" {
			msg.Body = msg.SenderName + " replaced this room with a new one"
		}
	case event.StatePinnedEvents:
		msg.Kind, msg.Body = KindState, msg.SenderName+" changed the pinned messages"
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
	if len(names) == 0 { // No heroes yet, as in a new DM with only an invite
		for uid := range r.Members {
			if uid != me {
				names = append(names, r.displayName(uid))
			}
		}
		sort.Strings(names)
		names = names[:min(len(names), 3)]
	}
	if len(names) > 0 {
		return strings.Join(names, ", ")
	}
	return "Empty room"
}

// isDirect trusts both sources: is_dm goes stale when m.direct changes, as
// sliding sync only sends it with other news of the room. Caller holds c.mu.
func (c *Client) isDirect(r *roomData) bool {
	return c.direct[r.ID] || (r.IsDirect != nil && *r.IsDirect) || (r.Invite && r.InviteDirect)
}

// snapshot returns the room list sorted by activity. Caller holds c.mu.
func (c *Client) snapshot() []Room {
	rooms := make([]Room, 0, len(c.rooms))
	spaces := c.spacesOf()
	for _, r := range c.rooms {
		if r.Left || r.Invite && c.ignored[r.Inviter] {
			continue
		}
		pinned := make([]string, len(r.Pinned))
		for i, eventID := range r.Pinned {
			pinned[i] = eventID.String()
		}
		rooms = append(rooms, Room{
			ID:         r.ID.String(),
			Name:       OneLine(r.computeName(c.cli.UserID)),
			Topic:      clean(r.Topic),
			Alias:      OneLine(r.Alias),
			Unread:     r.Unread,
			Highlight:  max(r.Highlight, r.Mentions),
			IsDirect:   c.isDirect(r),
			Encrypted:  r.Encrypted,
			Invite:     r.Invite,
			Order:      r.Order,
			MemberSize: r.MemberSize,
			Typing:     c.typingNames(r),

			Space:       r.Space,
			Spaces:      spaces[r.ID],
			Favourite:   r.Favourite,
			LowPriority: r.LowPriority,
			Notify:      c.notifyLevel[r.ID],
			Pinned:      pinned,

			Marked:         r.Marked,
			Replacement:    r.Replacement.String(),
			ReplacementVia: r.ReplacementVia,

			Inviter:  r.Inviter.String(),
			Avatar:   c.roomAvatar(r),
			Presence: c.roomPresence(r),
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
		msg := UpdateMsg{Rooms: c.snapshot(), Changed: c.changed, Gaps: c.gaps, Mode: c.mode, Err: c.lastErr, Notices: c.notices}
		c.notices = nil
		if msg.Err == "" {
			msg.Err = c.cryptoErr
		}
		c.changed, c.gaps = make(map[string]bool), make(map[string]bool)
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

// Paginate loads older messages into the room buffer. Returns false when the
// start of the room is reached.
func (c *Client) Paginate(ctx context.Context, roomID string) (bool, error) {
	c.mu.Lock()
	r, ok := c.rooms[id.RoomID(roomID)]
	if !ok {
		c.mu.Unlock()
		return false, nil // Left meanwhile
	}
	from := r.PrevBatch
	c.mu.Unlock()

	resp, err := c.cli.Messages(ctx, r.ID, from, "", mautrix.DirectionBackward, &mautrix.FilterPart{LazyLoadMembers: true}, 50)
	if err != nil {
		return true, err
	}
	c.fetchSenderDevices(ctx, r.ID, resp.Chunk)

	c.mu.Lock()
	defer c.mu.Unlock()

	if r.PrevBatch != from {
		return true, nil // Sync moved the buffer meanwhile: this page is not next to it
	}
	// Members as they were back then: only fills in who is unknown now
	for _, evt := range resp.State {
		if _, known := r.Members[id.UserID(evt.GetStateKey())]; !known && evt.Type.Type == event.StateMember.Type && id.UserID(evt.GetStateKey()) != c.cli.UserID {
			c.applyState(r, evt)
		}
	}

	var older []Message
	var relations []*event.Event
	for i := len(resp.Chunk) - 1; i >= 0; i-- { // Chunk is newest first
		if evt, msg, ok := c.receive(r, resp.Chunk[i]); ok {
			older = append(older, msg)
		} else if isRelation(evt) {
			relations = append(relations, evt)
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
			merged = append(merged, r.takeThreadMessage(m))
		}
	}
	r.Timeline = append(merged, r.Timeline...)
	// This page's relations are older than the pending ones from newer pages
	c.applyRelations(r, relations)
	c.retryPending(r)
	r.PrevBatch = resp.End
	c.changed[roomID] = true
	c.emit()

	return resp.End != "", nil
}
