package matrix

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strconv"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// Simplified sliding sync, MSC4186. One list sorted by recency whose window
// grows as the room list scrolls, plus a subscription for the open room.

const (
	slidingPageSize   = 100
	slidingPollMillis = 30000
	openRoomTimeline  = 50
)

var listRequiredState = [][2]string{
	{"m.room.name", ""},
	{"m.room.topic", ""},
	{"m.room.avatar", ""},
	{"m.room.encryption", ""},
	{"m.room.canonical_alias", ""},
	{"m.room.create", ""},
	{"m.room.power_levels", ""},
	{"m.room.tombstone", ""},
	{"m.space.child", "*"},
	{"m.room.member", "$ME"},
}

var openRoomRequiredState = append([][2]string{{"m.room.member", "$LAZY"}, {"m.room.pinned_events", ""}}, listRequiredState...)

type slidingState struct {
	pos        string
	end        int // Inclusive end of the list window
	count      int // Rooms the server has in the list
	asked, got int // Window end of the last request, and of the last response
	open       id.RoomID
	verifyRoom id.RoomID          // Room of a running in-room verification
	cancel     context.CancelFunc // Aborts the running long poll so new params apply now
	seen       map[id.RoomID]bool // Rooms on this connection, until all came once; see forget

	crypto        bool   // Olm machine ready: request to-device and e2ee data
	toDeviceSince string // Kept across connections, unlike pos
}

type ssList struct {
	Ranges        [][2]int    `json:"ranges"`
	RequiredState [][2]string `json:"required_state"`
	TimelineLimit int         `json:"timeline_limit"`
	Filters       *ssFilters  `json:"filters,omitempty"`
}

type ssFilters struct {
	RoomTypes []event.RoomType `json:"room_types,omitempty"`
}

type ssRoomSub struct {
	RequiredState [][2]string `json:"required_state"`
	TimelineLimit int         `json:"timeline_limit"`
}

type ssRequest struct {
	Lists             map[string]ssList       `json:"lists"`
	RoomSubscriptions map[id.RoomID]ssRoomSub `json:"room_subscriptions,omitempty"`
	Extensions        ssExtensions            `json:"extensions"`
}

type ssEnabled struct {
	Enabled bool   `json:"enabled"`
	Since   string `json:"since,omitempty"` // to_device only
}

type ssExtensions struct {
	ToDevice    *ssEnabled `json:"to_device,omitempty"`
	E2EE        *ssEnabled `json:"e2ee,omitempty"`
	AccountData *ssEnabled `json:"account_data,omitempty"`
	Receipts    *ssEnabled `json:"receipts,omitempty"`
	Typing      *ssEnabled `json:"typing,omitempty"`
}

// ssEphemeral is the receipts or typing extension: one event per room.
type ssEphemeral struct {
	Rooms map[id.RoomID]*event.Event `json:"rooms"`
}

type ssExtensionsResponse struct {
	ToDevice *struct {
		NextBatch string         `json:"next_batch"`
		Events    []*event.Event `json:"events"`
	} `json:"to_device"`
	E2EE *struct {
		DeviceLists mautrix.DeviceLists `json:"device_lists"`
		OTKCount    *mautrix.OTKCount   `json:"device_one_time_keys_count"`
	} `json:"e2ee"`
	AccountData *struct {
		Global []*event.Event               `json:"global"`
		Rooms  map[id.RoomID][]*event.Event `json:"rooms"`
	} `json:"account_data"`
	Receipts *ssEphemeral `json:"receipts"`
	Typing   *ssEphemeral `json:"typing"`
}

type ssHero struct {
	UserID      id.UserID `json:"user_id"`
	Displayname string    `json:"displayname"`
	AvatarURL   string    `json:"avatar_url"`
}

type ssRoom struct {
	Name              string         `json:"name"`
	Heroes            []ssHero       `json:"heroes"`
	Initial           bool           `json:"initial"`
	RequiredState     []*event.Event `json:"required_state"`
	InviteState       []*event.Event `json:"invite_state"`
	Timeline          []*event.Event `json:"timeline"`
	PrevBatch         string         `json:"prev_batch"`
	Limited           bool           `json:"limited"`
	NotificationCount *int           `json:"notification_count"`
	HighlightCount    *int           `json:"highlight_count"`
	JoinedCount       *int           `json:"joined_count"`
	IsDM              *bool          `json:"is_dm"`
}

type ssResponse struct {
	Pos   string `json:"pos"`
	Lists map[string]struct {
		Count int `json:"count"`
	} `json:"lists"`
	Rooms      map[id.RoomID]ssRoom `json:"rooms"`
	Extensions ssExtensionsResponse `json:"extensions"`
}

// request builds the next request body. Caller holds c.mu.
func (s *slidingState) request() ssRequest {
	if s.end == 0 {
		s.end = slidingPageSize - 1
	}
	s.asked = s.end
	req := ssRequest{Lists: map[string]ssList{
		"all": {Ranges: [][2]int{{0, s.end}}, RequiredState: listRequiredState, TimelineLimit: 1},
		// Quiet spaces sit far down the list, but the rail shows all of them
		"spaces": {Ranges: [][2]int{{0, slidingPageSize - 1}}, RequiredState: listRequiredState, TimelineLimit: 1,
			Filters: &ssFilters{RoomTypes: []event.RoomType{event.RoomTypeSpace}}},
	}}
	req.Extensions.AccountData = &ssEnabled{Enabled: true}
	req.Extensions.Receipts = &ssEnabled{Enabled: true}
	req.Extensions.Typing = &ssEnabled{Enabled: true}
	if s.crypto {
		req.Extensions.ToDevice = &ssEnabled{Enabled: true, Since: s.toDeviceSince}
		req.Extensions.E2EE = &ssEnabled{Enabled: true}
	}
	for _, roomID := range []id.RoomID{s.open, s.verifyRoom} {
		if roomID == "" {
			continue
		}
		if req.RoomSubscriptions == nil {
			req.RoomSubscriptions = map[id.RoomID]ssRoomSub{}
		}
		req.RoomSubscriptions[roomID] = ssRoomSub{RequiredState: openRoomRequiredState, TimelineLimit: openRoomTimeline}
	}
	return req
}

// wake aborts the running long poll. Caller holds c.mu.
func (s *slidingState) wake() {
	if s.cancel != nil {
		s.cancel()
	}
}

func (c *Client) runSliding(ctx context.Context) error {
	backoff := time.Second
	poll := false // The first request returns at once, even when resuming a saved pos
	for ctx.Err() == nil {
		reqCtx, cancel := context.WithCancel(ctx)
		c.mu.Lock()
		c.slide.cancel = cancel
		body := c.slide.request()
		pos := c.slide.pos
		if pos == "" {
			c.slide.seen = make(map[id.RoomID]bool)
		}
		c.mu.Unlock()

		resp, err := c.slidingRequest(reqCtx, pos, body, poll)
		woken := reqCtx.Err() != nil
		cancel()

		if err != nil {
			switch {
			case ctx.Err() != nil:
				return nil
			case woken:
				continue
			case errCode(err) == "M_UNKNOWN_POS":
				// Session expired on the server: start a new connection.
				c.mu.Lock()
				c.slide.pos = ""
				c.mu.Unlock()
				if poll || pos == "" { // At the start that is normal, later the server may do it each time
					sleep(ctx, backoff)
				}
				continue
			case sessionExpired(c, err):
				return nil
			case !poll && (errCode(err) == mautrix.MUnrecognized.ErrCode || statusCode(err) == http.StatusNotFound):
				// Once it worked this is a hiccup, such as a proxy during a restart
				return errSlidingUnsupported
			}
			c.setMode(ModeOffline, err.Error())
			if !sleep(ctx, backoff) {
				return nil
			}
			backoff = min(backoff*2, 30*time.Second)
			continue
		}

		backoff, poll = time.Second, true
		for roomID, room := range resp.Rooms {
			c.fetchSenderDevices(ctx, roomID, room.Timeline)
		}
		state := c.applySliding(resp)
		c.processCrypto(ctx, resp, state)
		c.advance(ctx, resp)
	}
	return nil
}

func (c *Client) slidingRequest(ctx context.Context, pos string, body ssRequest, poll bool) (*ssResponse, error) {
	query := map[string]string{"timeout": "0", "set_presence": c.OwnPresence()}
	if pos != "" {
		query["pos"] = pos
	}
	if pos != "" && poll {
		query["timeout"] = strconv.Itoa(slidingPollMillis)
	}
	url := c.cli.BuildURLWithQuery(mautrix.ClientURLPath{"unstable", slidingFeature, "sync"}, query)

	var resp ssResponse
	_, err := c.cli.MakeFullRequest(ctx, mautrix.FullRequest{
		Method:       http.MethodPost,
		URL:          url,
		RequestJSON:  body,
		ResponseJSON: &resp,
		MaxAttempts:  1,
	})
	if err != nil {
		return nil, err
	}
	if resp.Pos == "" {
		return nil, errors.New("sliding sync response without pos")
	}
	return &resp, nil
}

// applySliding merges rooms and account data. It returns the state events
// for the crypto state store. Caller must not hold c.mu.
func (c *Client) applySliding(resp *ssResponse) []*event.Event {
	c.mu.Lock()
	defer c.mu.Unlock()

	if ad := resp.Extensions.AccountData; ad != nil {
		c.applyAccountData(ad.Global)
	}
	var stateEvents []*event.Event

	grew := c.slide.asked > c.slide.got
	c.slide.got = c.slide.asked
	if list, ok := resp.Lists["all"]; ok {
		c.slide.count = list.Count
	}

	for roomID, room := range resp.Rooms {
		u := roomUpdate{
			ServerName: room.Name,
			state:      append(room.RequiredState, room.InviteState...),
			Timeline:   room.Timeline,
			limited:    room.Limited || room.Initial,
			PrevBatch:  room.PrevBatch,
			Unread:     room.NotificationCount,
			Highlight:  room.HighlightCount,
			MemberSize: room.JoinedCount,
			isDM:       room.IsDM,
			noNews:     grew,
		}
		if len(room.Heroes) > 0 {
			u.heroNames = make(map[id.UserID]string, len(room.Heroes))
			for _, h := range room.Heroes {
				u.Heroes = append(u.Heroes, h.UserID)
				u.heroNames[h.UserID] = h.Displayname
			}
		}
		c.applyRoom(roomID, u)
		for _, h := range room.Heroes {
			if h.AvatarURL != "" {
				c.rooms[roomID].setAvatar(h.UserID, h.AvatarURL)
			}
		}
		for _, evt := range u.state {
			evt.RoomID = roomID
			stateEvents = append(stateEvents, evt)
		}
		for _, evt := range room.Timeline {
			if evt.StateKey != nil {
				stateEvents = append(stateEvents, evt)
			}
		}
	}

	if c.slide.seen != nil {
		for roomID := range resp.Rooms {
			c.slide.seen[roomID] = true
		}
		// ponytail: a room left elsewhere stays until the window covers the
		// whole list, on accounts with more rooms than that after a room search
		if list, ok := resp.Lists["all"]; ok && c.slide.got >= list.Count-1 && len(c.slide.seen) >= list.Count {
			c.forget(c.slide.seen)
			c.slide.seen = nil
		}
	}

	if ad := resp.Extensions.AccountData; ad != nil {
		for roomID, events := range ad.Rooms {
			c.applyRoomAccountData(roomID, events)
		}
	}
	for _, ext := range []*ssEphemeral{resp.Extensions.Receipts, resp.Extensions.Typing} {
		if ext != nil {
			for roomID, evt := range ext.Rooms {
				c.applyEphemeral(roomID, evt)
			}
		}
	}

	c.mode, c.lastErr = ModeSliding, ""
	c.synced = true
	c.emit()
	return stateEvents
}

// forget drops the saved rooms that a new sync connection does not have: we
// left them with another client while this one was away, and the server only
// tells that on the old connection. Caller holds c.mu.
func (c *Client) forget(seen map[id.RoomID]bool) {
	for roomID := range c.rooms {
		if !seen[roomID] {
			delete(c.rooms, roomID)
			c.changed[roomID.String()] = true
		}
	}
}

// processCrypto feeds the e2ee and to_device extensions to the Olm machine,
// as the crypto helper does for /sync v2. Runs on the sync goroutine,
// outside c.mu.
func (c *Client) processCrypto(ctx context.Context, resp *ssResponse, state []*event.Event) {
	mach := c.mach // Set before sync starts
	if mach == nil {
		return
	}

	for _, evt := range state {
		c.markResent(ctx, evt)
		c.cli.StateStoreSyncHandler(ctx, evt)
		switch evt.Type {
		case event.StateMember:
			mach.HandleMemberEvent(ctx, evt)
		case event.StateHistoryVisibility:
			mach.HandleHistoryVisibility(ctx, evt)
		}
	}

	if e2ee := resp.Extensions.E2EE; e2ee != nil {
		before := c.snapshotIdentities(ctx, e2ee.DeviceLists.Changed)
		mach.HandleDeviceLists(ctx, &e2ee.DeviceLists, "")
		c.checkIdentities(ctx, e2ee.DeviceLists.Changed, before)
		if e2ee.OTKCount != nil { // Absent means unchanged, not zero
			mach.HandleOTKCounts(ctx, e2ee.OTKCount)
		}
	}

	c.mu.Lock()
	verify := c.verifyEvents
	c.verifyEvents = nil
	c.mu.Unlock()

	td := resp.Extensions.ToDevice
	if td == nil {
		c.dispatchVerification(ctx, verify)
		return
	}
	for _, evt := range td.Events {
		evt.Type.Class = event.ToDeviceEventType
		if err := evt.Content.ParseRaw(evt.Type); err != nil {
			log.Printf("[CRYPTO] Bad to-device event %s: %v", evt.Type.Type, err)
			continue
		}
		mach.HandleToDeviceEvent(ctx, evt)
		if isVerification(evt) {
			verify = append(verify, evt)
		}
	}
	mach.MarkOlmHashSavePoint(ctx)
	c.dispatchVerification(ctx, verify)
}

// advance moves the sync tokens past a response, once all of it is handled:
// after a crash the server sends it again. When sync stopped halfway the
// room keys in it may not be stored, so the tokens stay.
func (c *Client) advance(ctx context.Context, resp *ssResponse) {
	if ctx.Err() != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.slide.pos = resp.Pos
	if td := resp.Extensions.ToDevice; td != nil && c.crypto != nil {
		c.slide.toDeviceSince = td.NextBatch
	}
	c.dirty = true
}

// OpenRoom subscribes to the room so its timeline and members stream in.
// Only one room is subscribed at a time. No-op under /sync v2.
func (c *Client) OpenRoom(roomID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.mode == ModeV2 || c.slide.open == id.RoomID(roomID) {
		return
	}
	c.slide.open = id.RoomID(roomID)
	c.slide.wake()
}

// LoadMoreRooms grows the sliding window when the list is near its end.
func (c *Client) LoadMoreRooms() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.mode != ModeSliding || c.slide.count <= c.slide.end+1 {
		return
	}
	c.slide.end += slidingPageSize
	c.slide.wake()
}

// LoadAllRooms widens the sliding window to every room, so the room filter
// and the spaces can show rooms that were never scrolled in. The window stays wide.
// ponytail: one large response on accounts with thousands of rooms; switch to
// a server-side name filter once servers honour one (Tuwunel ignores
// room_name_like).
func (c *Client) LoadAllRooms() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.mode != ModeSliding || c.slide.count <= c.slide.end+1 {
		return
	}
	c.slide.end = c.slide.count - 1
	c.slide.wake()
}
