package matrix

import (
	"context"
	"encoding/json"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// v2Syncer reports failed syncs to the UI. It embeds DefaultSyncer so the
// crypto helper can hook into it later (it needs an ExtensibleSyncer).
type v2Syncer struct {
	*mautrix.DefaultSyncer
	c *Client
}

func (s v2Syncer) OnFailedSync(_ *mautrix.RespSync, err error) (time.Duration, error) {
	if errCode(err) == mautrix.MUnknownToken.ErrCode {
		return 0, err // Stops SyncWithContext
	}
	s.c.setMode(ModeOffline, err.Error())
	return 5 * time.Second, nil
}

// ProcessResponse saves the token once the batch is handled. When sync
// stopped halfway the token stays, so the server sends the room keys again.
func (s v2Syncer) ProcessResponse(ctx context.Context, resp *mautrix.RespSync, since string) error {
	err := s.DefaultSyncer.ProcessResponse(ctx, resp, since)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// Also after an error, which is a panic: the same batch would panic again
	s.c.mu.Lock()
	defer s.c.mu.Unlock()
	s.c.nextBatch, s.c.dirty = resp.NextBatch, true
	return err
}

// setupSyncer installs the /sync v2 syncer. The crypto helper needs it even
// under sliding sync. The client is its own sync store: next_batch is saved
// together with the room state it belongs to.
func (c *Client) setupSyncer() {
	syncer := mautrix.NewDefaultSyncer()
	syncer.FilterJSON = &mautrix.Filter{Room: &mautrix.RoomFilter{
		Timeline: &mautrix.FilterPart{Limit: 30, LazyLoadMembers: true},
		State:    &mautrix.FilterPart{LazyLoadMembers: true},
	}}
	syncer.OnSync(func(ctx context.Context, resp *mautrix.RespSync, since string) bool {
		c.v2Identities = c.snapshotIdentities(ctx, resp.DeviceLists.Changed)
		for roomID, room := range resp.Rooms.Join {
			c.fetchSenderDevices(ctx, roomID, room.Timeline.Events)
		}
		c.applyV2(resp, since == "")
		c.cli.SyncPresence = event.Presence(c.OwnPresence()) // Only the sync goroutine reads it
		return true
	})
	syncer.OnEvent(c.markResent) // Global listeners run before the crypto helper's member handler
	c.cli.Syncer = v2Syncer{DefaultSyncer: syncer, c: c}
	c.cli.Store = c
	c.cli.SyncPresence = event.Presence(c.OwnPresence()) // Else syncing makes us online
}

// afterV2Crypto runs after the crypto helper handled a /sync v2 batch: the
// device lists and to-device events are processed by then.
func (c *Client) afterV2Crypto() {
	c.cli.Syncer.(v2Syncer).OnSync(func(ctx context.Context, resp *mautrix.RespSync, _ string) bool {
		c.checkIdentities(ctx, resp.DeviceLists.Changed, c.v2Identities)
		c.mu.Lock()
		verify := c.verifyEvents
		c.verifyEvents = nil
		c.mu.Unlock()
		for _, evt := range resp.ToDevice.Events {
			if isVerification(evt) {
				verify = append(verify, evt)
			}
		}
		c.dispatchVerification(ctx, verify)
		return true
	})
}

func (c *Client) runV2(ctx context.Context) {
	// mautrix long-polls from the first request when resuming a saved token.
	// /versions just answered, so the server is reachable: show the mode now.
	c.mu.Lock()
	resumed := c.nextBatch != ""
	c.mu.Unlock()
	if resumed {
		c.setMode(ModeV2, "")
	}
	for ctx.Err() == nil {
		err := c.cli.SyncWithContext(ctx)
		if ctx.Err() != nil {
			return
		}
		if sessionExpired(c, err) {
			return
		}
		if err != nil {
			c.setMode(ModeOffline, err.Error())
		}
		sleep(ctx, 5*time.Second)
	}
}

// mautrix.SyncStore. The filter is created again on each start.
func (c *Client) SaveFilterID(context.Context, id.UserID, string) error { return nil }
func (c *Client) LoadFilterID(context.Context, id.UserID) (string, error) {
	return "", nil
}

// SaveNextBatch does nothing: mautrix calls it before it handles the batch.
// See v2Syncer.ProcessResponse.
func (c *Client) SaveNextBatch(context.Context, id.UserID, string) error { return nil }

func (c *Client) LoadNextBatch(context.Context, id.UserID) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.nextBatch, nil
}

// applyV2 merges a /sync v2 batch. The initial one has every room.
func (c *Client) applyV2(resp *mautrix.RespSync, initial bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.applyAccountData(resp.AccountData.Events)

	for roomID, room := range resp.Rooms.Join {
		u := roomUpdate{
			Heroes:    room.Summary.Heroes,
			state:     room.State.Events,
			Timeline:  room.Timeline.Events,
			limited:   room.Timeline.Limited,
			PrevBatch: room.Timeline.PrevBatch,
		}
		if n := room.Summary.MemberCount(); n > 0 {
			u.MemberSize = &n
		}
		if room.UnreadNotifications != nil {
			u.Unread = &room.UnreadNotifications.NotificationCount
			u.Highlight = &room.UnreadNotifications.HighlightCount
		}
		c.applyRoom(roomID, u)
		for _, evt := range room.Ephemeral.Events {
			c.applyEphemeral(roomID, evt)
		}
		c.applyRoomAccountData(roomID, room.AccountData.Events)
	}
	for roomID, room := range resp.Rooms.Invite {
		c.applyRoom(roomID, roomUpdate{state: room.State.Events})
	}
	for roomID := range resp.Rooms.Leave {
		delete(c.rooms, roomID)
	}
	if initial {
		seen := make(map[id.RoomID]bool)
		for roomID := range resp.Rooms.Join {
			seen[roomID] = true
		}
		for roomID := range resp.Rooms.Invite {
			seen[roomID] = true
		}
		c.forget(seen)
	}

	c.mode, c.lastErr = ModeV2, ""
	c.synced = true
	c.emit()
}

// applyAccountData reads m.direct, m.push_rules and m.ignored_user_list from
// global account data. Caller holds c.mu.
func (c *Client) applyAccountData(events []*event.Event) {
	for _, evt := range events {
		if evt.Type.Type == event.AccountDataPushRules.Type {
			c.applyPushRules(evt.Content.VeryRaw)
			continue
		}
		if evt.Type.Type == event.AccountDataIgnoredUserList.Type {
			var list ignoredList
			if json.Unmarshal(evt.Content.VeryRaw, &list) == nil {
				c.applyIgnored(list)
			}
			continue
		}
		if evt.Type.Type != event.AccountDataDirectChats.Type {
			continue
		}
		evt.Type.Class = event.AccountDataEventType
		_ = evt.Content.ParseRaw(event.AccountDataDirectChats)
		if direct, ok := evt.Content.Parsed.(*event.DirectChatsEventContent); ok {
			c.direct = make(map[id.RoomID]bool)
			for _, rooms := range *direct {
				for _, roomID := range rooms {
					c.direct[roomID] = true
				}
			}
		}
	}
}
