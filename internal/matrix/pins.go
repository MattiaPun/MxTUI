package matrix

import (
	"context"
	"log"
	"slices"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// maxPinned bounds the messages the pinned list loads, the newest pins.
// ponytail: one request after the other for those not in the buffer; load
// them side by side if rooms with many old pins feel slow.
const maxPinned = 50

// Pin pins or unpins a message. It changes the list on the server, not the
// one sync brought, or it would undo what others pinned meanwhile.
func (c *Client) Pin(ctx context.Context, roomID, eventID string, on bool) error {
	rid, target := id.RoomID(roomID), id.EventID(eventID)
	var content event.PinnedEventsEventContent
	err := c.cli.StateEvent(ctx, rid, event.StatePinnedEvents, "", &content)
	if err != nil && errCode(err) != mautrix.MNotFound.ErrCode {
		return err
	}
	if slices.Contains(content.Pinned, target) == on {
		return nil
	}
	pinned := slices.DeleteFunc(append([]id.EventID{}, content.Pinned...), func(e id.EventID) bool { return e == target })
	if on {
		pinned = append(pinned, target)
	}
	_, err = c.cli.SendStateEvent(ctx, rid, event.StatePinnedEvents, "", &event.PinnedEventsEventContent{Pinned: pinned})
	return err
}

// Pinned loads the pinned messages of a room, the newest pin first. One that
// cannot be read has only an ID and a body, so it can still be unpinned.
func (c *Client) Pinned(ctx context.Context, roomID string) []Message {
	c.mu.Lock()
	var pinned []id.EventID
	if r := c.rooms[id.RoomID(roomID)]; r != nil {
		pinned = slices.Clone(r.Pinned)
	}
	c.mu.Unlock()
	slices.Reverse(pinned)
	var out []Message
	for _, eventID := range pinned[:min(len(pinned), maxPinned)] {
		msg, err := c.FetchMessage(ctx, roomID, eventID.String())
		if err != nil {
			log.Printf("[ROOMS] Pinned message %s: %v", eventID, err)
			msg = Message{ID: eventID.String(), Body: "message not available"}
		}
		out = append(out, msg)
	}
	return out
}
