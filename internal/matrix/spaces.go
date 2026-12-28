package matrix

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"
	"sync"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
	"maunium.net/go/mautrix/pushrules"
)

// Spaces, the room directory, room creation, tags, notification levels and
// the member list.

// Notification levels of a room. Empty means the account default.
const (
	NotifyAll      = "all messages"
	NotifyMentions = "mentions only"
	NotifyMuted    = "muted"
)

// Room tags the UI can toggle.
const (
	TagFavourite   = string(event.RoomTagFavourite)
	TagLowPriority = string(event.RoomTagLowPriority)
)

// spacesOf maps each room to the joined spaces that contain it, directly or
// through a joined subspace. Caller holds c.mu.
func (c *Client) spacesOf() map[id.RoomID][]string {
	out := make(map[id.RoomID][]string)
	for _, space := range c.rooms {
		if !space.Space || space.Left || space.Invite {
			continue
		}
		seen := map[id.RoomID]bool{space.ID: true} // Spaces may contain each other
		todo := []*roomData{space}
		for len(todo) > 0 {
			r := todo[0]
			todo = todo[1:]
			for child := range r.Children {
				if seen[child] {
					continue
				}
				seen[child] = true
				out[child] = append(out[child], space.ID.String())
				if sub := c.rooms[child]; sub != nil && sub.Space && !sub.Left && !sub.Invite {
					todo = append(todo, sub)
				}
			}
		}
	}
	return out
}

// markedUnreadOld is what clients used before m.marked_unread was in the spec.
const markedUnreadOld = "com.famedly.marked_unread"

// applyRoomAccountData reads the tags and the unread mark of a known room.
// Caller holds c.mu.
func (c *Client) applyRoomAccountData(roomID id.RoomID, events []*event.Event) {
	r, ok := c.rooms[roomID]
	if !ok {
		return
	}
	current := false // The mark came under its current name, which wins
	for _, evt := range events {
		switch evt.Type.Type {
		case event.AccountDataRoomTags.Type:
			var content event.TagEventContent
			if json.Unmarshal(evt.Content.VeryRaw, &content) == nil {
				_, r.Favourite = content.Tags[event.RoomTagFavourite]
				_, r.LowPriority = content.Tags[event.RoomTagLowPriority]
			}
		case event.AccountDataMarkedUnread.Type, markedUnreadOld:
			var content event.MarkedUnreadEventContent
			if old := evt.Type.Type == markedUnreadOld; old && current || json.Unmarshal(evt.Content.VeryRaw, &content) != nil {
				continue
			} else if !old {
				current = true
			}
			r.Marked = content.Unread
		}
	}
}

// applyPushRules reads the per-room notification levels, stored the way
// other clients do: an override rule named after the room mutes it, a room
// rule without notify leaves only mentions. Caller holds c.mu.
func (c *Client) applyPushRules(raw json.RawMessage) {
	type rule struct {
		ID      string `json:"rule_id"`
		Enabled bool   `json:"enabled"`
		Actions []any  `json:"actions"`
	}
	var content struct {
		Global struct {
			Override []rule `json:"override"`
			Room     []rule `json:"room"`
		} `json:"global"`
	}
	if json.Unmarshal(raw, &content) != nil {
		return
	}
	c.notifyLevel = make(map[id.RoomID]string)
	for _, r := range content.Global.Room {
		if r.Enabled {
			c.notifyLevel[id.RoomID(r.ID)] = NotifyMentions
			if slices.Contains(r.Actions, any("notify")) {
				c.notifyLevel[id.RoomID(r.ID)] = NotifyAll
			}
		}
	}
	for _, r := range content.Global.Override { // Wins, as on the server
		if strings.HasPrefix(r.ID, "!") && r.Enabled && !slices.Contains(r.Actions, any("notify")) {
			c.notifyLevel[id.RoomID(r.ID)] = NotifyMuted
		}
	}

	var rules struct {
		Global *pushrules.PushRuleset `json:"global"`
	}
	if err := json.Unmarshal(raw, &rules); err != nil {
		log.Printf("[SYNC] Push rules: %v", err)
	}
	c.rules, c.rawRules = rules.Global, slices.Clone(raw)
}

// SetTag adds or removes a room tag. Favourite and low priority exclude
// each other. Sync brings the result back.
func (c *Client) SetTag(ctx context.Context, roomID, tag string, on bool) error {
	rid := id.RoomID(roomID)
	if !on {
		return c.cli.RemoveTag(ctx, rid, event.RoomTag(tag))
	}
	other := event.RoomTagLowPriority
	if tag == TagLowPriority {
		other = event.RoomTagFavourite
	}
	c.mu.Lock()
	r := c.rooms[rid]
	hasOther := r != nil && (r.Favourite && other == event.RoomTagFavourite || r.LowPriority && other == event.RoomTagLowPriority)
	c.mu.Unlock()
	if hasOther {
		if err := c.cli.RemoveTag(ctx, rid, other); err != nil {
			return err
		}
	}
	return c.cli.AddTag(ctx, rid, event.RoomTag(tag), 0.5)
}

// SetMuted silences a room, or gives it back its earlier notifications.
func (c *Client) SetMuted(ctx context.Context, roomID string, muted bool) error {
	if !muted {
		return c.dropRule(ctx, pushrules.OverrideRule, roomID)
	}
	return c.cli.PutPushRule(ctx, "global", pushrules.OverrideRule, roomID, &mautrix.ReqPutPushRule{
		Actions:    []*pushrules.PushAction{},
		Conditions: []*pushrules.PushCondition{{Kind: pushrules.KindEventMatch, Key: "room_id", Pattern: &roomID}},
	})
}

// SetNotify sets the notification level of a room, empty for the account
// default. Sync brings the result back.
func (c *Client) SetNotify(ctx context.Context, roomID, level string) error {
	if level == NotifyMuted {
		return c.SetMuted(ctx, roomID, true)
	}
	if level == "" {
		if err := c.dropRule(ctx, pushrules.RoomRule, roomID); err != nil {
			return err
		}
	} else {
		actions := []*pushrules.PushAction{}
		if level == NotifyAll {
			actions = append(actions, &pushrules.PushAction{Action: pushrules.ActionNotify})
		}
		if err := c.cli.PutPushRule(ctx, "global", pushrules.RoomRule, roomID, &mautrix.ReqPutPushRule{Actions: actions}); err != nil {
			return err
		}
	}
	return c.SetMuted(ctx, roomID, false)
}

// dropRule deletes a push rule that may not exist.
func (c *Client) dropRule(ctx context.Context, kind pushrules.PushRuleType, roomID string) error {
	err := c.cli.DeletePushRule(ctx, "global", kind, roomID)
	if errCode(err) == mautrix.MNotFound.ErrCode {
		return nil
	}
	return err
}

// SetUnread marks a room as unread, or takes the mark away.
func (c *Client) SetUnread(ctx context.Context, roomID string, on bool) error {
	rid := id.RoomID(roomID)
	err := c.cli.SetRoomAccountData(ctx, rid, event.AccountDataMarkedUnread.Type, &event.MarkedUnreadEventContent{Unread: on})
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if r := c.rooms[rid]; r != nil {
		r.Marked = on
		c.emit()
	}
	return nil
}

func (c *Client) isMarked(roomID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.rooms[id.RoomID(roomID)]
	return r != nil && r.Marked
}

// MarkRoomRead moves the read marker to the newest message we know.
func (c *Client) MarkRoomRead(ctx context.Context, roomID string) error {
	last := c.NewestEvent(roomID)
	if last == "" && c.isMarked(roomID) {
		return c.SetUnread(ctx, roomID, false)
	}
	if last == "" {
		return errors.New("no message to mark as read yet: open the room first")
	}
	return c.MarkRead(ctx, roomID, last)
}

// Forget leaves a room and drops it from the account's history.
func (c *Client) Forget(ctx context.Context, roomID string) error {
	if err := c.Leave(ctx, roomID); err != nil {
		return err
	}
	_, err := c.cli.ForgetRoom(ctx, id.RoomID(roomID))
	return err
}

// Kick removes a member or withdraws an invite.
func (c *Client) Kick(ctx context.Context, roomID, userID, reason string) error {
	_, err := c.cli.KickUser(ctx, id.RoomID(roomID), &mautrix.ReqKickUser{UserID: id.UserID(userID), Reason: reason})
	return err
}

func (c *Client) Ban(ctx context.Context, roomID, userID, reason string) error {
	_, err := c.cli.BanUser(ctx, id.RoomID(roomID), &mautrix.ReqBanUser{UserID: id.UserID(userID), Reason: reason})
	return err
}

func (c *Client) Unban(ctx context.Context, roomID, userID string) error {
	_, err := c.cli.UnbanUser(ctx, id.RoomID(roomID), &mautrix.ReqUnbanUser{UserID: id.UserID(userID)})
	return err
}

// NewRoom describes a room or space to create.
type NewRoom struct {
	Name      string
	Topic     string
	Alias     string // Local part of the public address, may be empty
	Public    bool   // Anyone can join, and the directory lists it
	Encrypted bool
	Space     bool
	Parent    string // Space to add it to, may be empty
}

// CreateRoom creates a room or space and returns its ID. The ID is set even
// when only adding it to the parent space failed.
func (c *Client) CreateRoom(ctx context.Context, n NewRoom) (string, error) {
	req := &mautrix.ReqCreateRoom{Name: n.Name, Topic: n.Topic, Preset: "private_chat", Visibility: "private"}
	if n.Public {
		req.Preset, req.Visibility, req.RoomAliasName = "public_chat", "public", n.Alias
	}
	if n.Space {
		req.CreationContent = map[string]any{"type": event.RoomTypeSpace}
	} else if n.Encrypted {
		req.InitialState = []*event.Event{encryptionState()}
	}
	resp, err := c.cli.CreateRoom(ctx, req)
	if err != nil {
		return "", err
	}
	if n.Parent != "" {
		_, err := c.cli.SendStateEvent(ctx, id.RoomID(n.Parent), event.StateSpaceChild, resp.RoomID.String(),
			&event.SpaceChildEventContent{Via: []string{c.cli.UserID.Homeserver()}})
		if err != nil {
			return resp.RoomID.String(), fmt.Errorf("created, but not added to the space: %w", err)
		}
	}
	return resp.RoomID.String(), nil
}

func encryptionState() *event.Event {
	return &event.Event{
		Type:     event.StateEncryption,
		StateKey: new(string),
		Content:  event.Content{Parsed: &event.EncryptionEventContent{Algorithm: id.AlgorithmMegolmV1}},
	}
}

// PublicRoom is a room in the directory or in a space, joined or not.
type PublicRoom struct {
	ID      string
	Name    string
	Alias   string
	Topic   string
	Members int
	Space   bool
	Joined  bool
	Via     []string // Servers to join through
}

// ParseDirectoryQuery splits "server:matrix.org words" into the server to ask,
// empty for our own, and the words to search for.
func ParseDirectoryQuery(query string) (server, words string) {
	var rest []string
	for _, word := range strings.Fields(query) {
		if name, ok := strings.CutPrefix(word, "server:"); ok {
			server = name
		} else {
			rest = append(rest, word)
		}
	}
	return server, strings.Join(rest, " ")
}

// Directory searches the public rooms of our homeserver, or of the one that
// the query names.
// ponytail: first 50 results only, a narrower search finds the rest.
func (c *Client) Directory(ctx context.Context, query string) ([]PublicRoom, error) {
	server, words := ParseDirectoryQuery(query)
	resp, err := c.cli.PublicRooms(ctx, &mautrix.ReqPublicRooms{Limit: 50, Server: server, Filter: &mautrix.PublicRoomsFilter{GenericSearchTerm: words}})
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []PublicRoom
	for _, info := range resp.Chunk {
		room := c.publicRoom(info)
		if server != "" {
			room.Via = []string{server}
		}
		out = append(out, room)
	}
	return out, nil
}

// SpaceRooms lists the rooms of a space, with the ones we did not join.
// ponytail: first page of the hierarchy only (100 rooms).
func (c *Client) SpaceRooms(ctx context.Context, spaceID string) ([]PublicRoom, error) {
	resp, err := c.cli.Hierarchy(ctx, id.RoomID(spaceID), &mautrix.ReqHierarchy{Limit: 100})
	if err != nil {
		return nil, err
	}
	via := make(map[string][]string)
	for _, chunk := range resp.Rooms {
		for _, evt := range chunk.ChildrenState {
			var child event.SpaceChildEventContent
			if json.Unmarshal(evt.Content.VeryRaw, &child) == nil && evt.StateKey != nil {
				via[*evt.StateKey] = append(via[*evt.StateKey], child.Via...)
			}
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []PublicRoom
	for _, chunk := range resp.Rooms {
		if chunk.RoomID.String() == spaceID {
			continue
		}
		room := c.publicRoom(&chunk.PublicRoomInfo)
		room.Via = via[room.ID]
		out = append(out, room)
	}
	return out, nil
}

// publicRoom converts a directory entry. Caller holds c.mu.
func (c *Client) publicRoom(info *mautrix.PublicRoomInfo) PublicRoom {
	r := c.rooms[info.RoomID]
	return PublicRoom{
		ID:      info.RoomID.String(),
		Name:    cmp.Or(info.Name, info.CanonicalAlias.String(), info.RoomID.String()),
		Alias:   info.CanonicalAlias.String(),
		Topic:   info.Topic,
		Members: info.NumJoinedMembers,
		Space:   info.RoomType == event.RoomTypeSpace,
		Joined:  r != nil && !r.Left && !r.Invite,
	}
}

// RoomInfo is what the room info view shows besides the Room itself.
type RoomInfo struct {
	Members []Member // Joined, then invited, then banned; by power level and name

	CanInvite, CanKick, CanBan bool
	MyPower                    int

	Named                      bool // It has a name of its own, not one made from its members
	CanName, CanTopic, CanRole bool
	DefaultPower               int // Of members without a role
}

// levels returns a copy of the power levels that knows the room creators,
// who outrank everyone since room version 12. Caller holds c.mu.
func (r *roomData) levels() *event.PowerLevelsEventContent {
	pl := &event.PowerLevelsEventContent{}
	if r.Power != nil {
		pl = r.Power.Clone()
	}
	if r.Create != nil {
		parse(r.Create)
		pl.CreateEvent = r.Create
	}
	return pl
}

// RoomInfo fetches the full member list: sync only brings the members that
// wrote something.
func (c *Client) RoomInfo(ctx context.Context, roomID string) (RoomInfo, error) {
	rid := id.RoomID(roomID)
	mach := c.refs().mach
	resp, err := c.fetchMembers(ctx, mach, rid, false, mautrix.ReqMembers{NotMembership: event.MembershipLeave})
	if err != nil {
		return RoomInfo{}, err
	}

	c.mu.Lock()
	r := c.rooms[rid]
	if r == nil {
		c.mu.Unlock()
		return RoomInfo{}, errors.New("not in this room anymore")
	}
	pl, encrypted, named, ignored := r.levels(), r.Encrypted, r.Name != "", maps.Clone(c.ignored)
	c.mu.Unlock()

	me := pl.GetUserLevel(c.cli.UserID)
	info := RoomInfo{MyPower: me, CanInvite: me >= pl.Invite(), CanKick: me >= pl.Kick(), CanBan: me >= pl.Ban()}
	info.Named, info.DefaultPower = named, pl.UsersDefault
	info.CanName, info.CanTopic = me >= pl.GetEventLevel(event.StateRoomName), me >= pl.GetEventLevel(event.StateTopic)
	info.CanRole = me >= pl.GetEventLevel(event.StatePowerLevels)
	for _, evt := range resp.Chunk {
		content, ok := evt.Content.Parsed.(*event.MemberEventContent)
		if !ok {
			continue
		}
		uid := id.UserID(evt.GetStateKey())
		m := Member{ID: uid.String(), Name: content.Displayname, Membership: string(content.Membership), Power: pl.GetUserLevel(uid), Avatar: string(content.AvatarURL), Ignored: ignored[uid]}
		if m.Name == "" {
			m.Name = (&roomData{}).displayName(uid)
		}
		if encrypted && mach != nil {
			m.Verified, _ = mach.IsUserTrusted(ctx, uid)
		}
		info.Members = append(info.Members, m)
	}
	order := map[string]int{"join": 0, "invite": 1, "knock": 2, "ban": 3}
	slices.SortFunc(info.Members, func(a, b Member) int {
		return cmp.Or(
			cmp.Compare(order[a.Membership], order[b.Membership]),
			cmp.Compare(b.Power, a.Power),
			cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
			cmp.Compare(a.ID, b.ID),
		)
	})
	return info, nil
}

// SetRole changes the power level of one member. The rest of the power levels
// goes back as the server has it, with the keys we do not know.
func (c *Client) SetRole(ctx context.Context, roomID, userID string, power int) error {
	rid := id.RoomID(roomID)
	var content map[string]any
	if err := c.cli.StateEvent(ctx, rid, event.StatePowerLevels, "", &content); err != nil {
		return err
	}
	if content == nil {
		return errors.New("the room has no power levels")
	}
	users, _ := content["users"].(map[string]any)
	if users == nil {
		users = make(map[string]any)
		content["users"] = users
	}
	users[userID] = power
	if base, _ := content["users_default"].(float64); float64(power) == base {
		delete(users, userID)
	}
	if _, err := c.cli.SendStateEvent(ctx, rid, event.StatePowerLevels, "", content); err != nil {
		return err
	}

	// The member list loads again now, maybe before sync brings the change
	var levels event.PowerLevelsEventContent
	raw, err := json.Marshal(content)
	if err == nil {
		err = json.Unmarshal(raw, &levels)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if r := c.rooms[rid]; r != nil && err == nil {
		r.Power = &levels
	}
	return nil
}

// Presence asks for the presence of a few users. Users without one, and
// servers with presence off, are left out.
func (c *Client) Presence(ctx context.Context, users []string) map[string]string {
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, 5) // Requests at once
	out := make(map[string]string)
	for _, user := range users {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			if resp, err := c.cli.GetPresence(ctx, id.UserID(user)); err == nil {
				mu.Lock()
				out[user] = string(resp.Presence)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return out
}
