package matrix

import (
	"sort"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// applyEphemeral handles m.receipt and m.typing for a known room, from
// either sync API. Caller holds c.mu.
func (c *Client) applyEphemeral(roomID id.RoomID, evt *event.Event) {
	r, ok := c.rooms[roomID]
	if !ok || evt == nil {
		return
	}
	evt.Type.Class = event.EphemeralEventType
	if evt.Content.Parsed == nil && evt.Content.ParseRaw(evt.Type) != nil {
		return
	}
	switch content := evt.Content.Parsed.(type) {
	case *event.ReceiptEventContent:
		if r.Receipts == nil {
			r.Receipts = make(map[id.UserID]string)
		}
		at := make(map[id.UserID]int64) // The newest of a user counts, in a thread or not
		for eventID, receipts := range *content {
			for _, kind := range []event.ReceiptType{event.ReceiptTypeRead, event.ReceiptTypeReadPrivate} {
				if own, ok := receipts[kind][c.cli.UserID]; ok {
					r.read(own.Timestamp.UnixMilli())
				}
			}
			for uid, rec := range receipts[event.ReceiptTypeRead] {
				ts := rec.Timestamp.UnixMilli()
				if old, ok := at[uid]; (rec.ThreadID == "" || rec.ThreadID == event.ReadReceiptThreadMain) && (!ok || ts > old) {
					r.Receipts[uid], at[uid] = eventID.String(), ts
				}
			}
		}
	case *event.TypingEventContent:
		r.typing = content.UserIDs
	default:
		return
	}
	c.changed[roomID.String()] = true
}

// typingNames lists the others typing in the room. Caller holds c.mu.
func (c *Client) typingNames(r *roomData) []string {
	var names []string
	for _, uid := range r.typing {
		if uid != c.cli.UserID && !c.ignored[uid] {
			names = append(names, r.displayName(uid))
		}
	}
	return names
}

// seenBy lists the others whose read receipt is on msg.
// ponytail: exact match only; a receipt on a later reaction or edit does
// not count, because those events are not in the buffer. Caller holds c.mu.
func (c *Client) seenBy(r *roomData, msg Message) []string {
	var names []string
	for uid, eventID := range r.Receipts {
		if eventID == msg.ID && uid != c.cli.UserID && uid.String() != msg.Sender && !c.ignored[uid] {
			names = append(names, r.displayName(uid))
		}
	}
	sort.Strings(names)
	return names
}
