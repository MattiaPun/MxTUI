package matrix

import (
	"context"
	"log"
	"slices"
	"strings"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
	"maunium.net/go/mautrix/pushrules"
)

// Notifications from the account's push rules, and presence.

// ruleRoom answers what push rule conditions ask about a room.
type ruleRoom struct {
	name    string
	members int
	power   *event.PowerLevelsEventContent
}

func (r ruleRoom) GetOwnDisplayname() string                      { return r.name }
func (r ruleRoom) GetMemberCount() int                            { return r.members }
func (r ruleRoom) GetPowerLevels() *event.PowerLevelsEventContent { return r.power }

// maxNotices bounds what waits for the UI.
const maxNotices = 50

// judge runs the push rules on a new message. The server cannot see mentions
// in encrypted rooms, so those are counted here. Caller holds c.mu.
func (c *Client) judge(r *roomData, evt *event.Event, msg Message) {
	news, late := r.late[evt.ID] // Not news: it came in while the app was closed
	if evt.Sender == c.cli.UserID {
		r.Mentions = 0
		r.read(evt.Timestamp) // Who writes has read the room
		return
	}
	if c.ignored[evt.Sender] {
		return
	}
	// A verification request has a popup of its own
	if msg.Kind == KindState || evt.Type != event.EventMessage && evt.Type != event.EventSticker && evt.Type != event.EventUnstablePollStart {
		return
	}
	var notify, highlight bool
	for _, a := range c.rules.GetActions(ruleRoom{r.displayName(c.cli.UserID), r.MemberSize, r.levels()}, evt) {
		if a.Action == pushrules.ActionNotify {
			notify = true
		}
		if a.Action == pushrules.ActionSetTweak && a.Tweak == pushrules.TweakHighlight {
			highlight = a.Value != false // On when there is no value
		}
	}
	if highlight && r.Encrypted && (!late || evt.Timestamp > r.ReadAt) {
		r.Mentions++
		r.MentionAt = min(max(r.MentionAt, evt.Timestamp), time.Now().UnixMilli()) // The sender may have a fast clock
	}
	if notify && (news || !late) {
		c.notice(Notice{
			RoomID:    r.ID.String(),
			RoomName:  OneLine(r.computeName(c.cli.UserID)),
			Direct:    c.isDirect(r),
			Highlight: highlight,
			Msg:       c.show(r, msg),
		})
	}
}

// notice queues a notice, unless the first sync is still catching up.
// Caller holds c.mu.
func (c *Client) notice(n Notice) {
	if c.synced && len(c.notices) < maxNotices {
		c.notices = append(c.notices, n)
	}
}

// read notes that the user has read the room up to a time, maybe in
// another client. The server cannot say so for the mentions we count.
func (r *roomData) read(at int64) {
	r.ReadAt = max(r.ReadAt, at)
	if r.MentionAt <= r.ReadAt {
		r.Mentions = 0
	}
}

// ReadAt is the time up to which the user has read a room, in Unix
// milliseconds, or 0 when unknown.
func (c *Client) ReadAt(roomID string) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if r := c.rooms[id.RoomID(roomID)]; r != nil {
		return r.ReadAt
	}
	return 0
}

func (r *roomData) keepLate(eventID id.EventID, news bool) {
	if r.late == nil {
		r.late = make(map[id.EventID]bool)
	}
	r.late[eventID] = news
}

func (r *roomData) setAvatar(uid id.UserID, url string) {
	if r.Avatars == nil {
		r.Avatars = make(map[id.UserID]string)
	}
	if url == "" {
		delete(r.Avatars, uid)
		return
	}
	r.Avatars[uid] = url
}

// roomAvatar is the picture of a room, or of the partner in a direct chat.
// Caller holds c.mu.
func (c *Client) roomAvatar(r *roomData) string {
	if r.Avatar != "" || !c.isDirect(r) {
		return r.Avatar
	}
	return r.Avatars[id.UserID(c.partner(r))]
}

// MyAvatar is the own picture in a room.
func (c *Client) MyAvatar(roomID string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if r := c.rooms[id.RoomID(roomID)]; r != nil {
		return r.Avatars[c.cli.UserID]
	}
	return ""
}

// --- PRESENCE ---

// PresenceStates, in the order the toggle goes through them.
var PresenceStates = []string{string(event.PresenceOnline), string(event.PresenceUnavailable), string(event.PresenceOffline)}

const (
	presenceEvery = time.Minute // Servers let presence expire
	presenceRooms = 30          // Direct chats to ask about, one request each
)

func (c *Client) roomPresence(r *roomData) string {
	if !c.isDirect(r) || r.Invite {
		return ""
	}
	return c.presence[id.UserID(c.partner(r))]
}

// OwnPresence is the state shown to others.
func (c *Client) OwnPresence() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !slices.Contains(PresenceStates, c.own) {
		return PresenceStates[0]
	}
	return c.own
}

// SetPresence changes the state shown to others. presenceLoop keeps it alive.
func (c *Client) SetPresence(ctx context.Context, state string) error {
	c.mu.Lock()
	c.own = state
	c.mu.Unlock()
	return c.cli.SetPresence(ctx, mautrix.ReqPresence{Presence: event.Presence(state)})
}

// presenceLoop keeps the own presence alive and asks for the presence of the
// partners in direct chats: sliding sync has no presence at all.
func (c *Client) presenceLoop(ctx context.Context) {
	for sleep(ctx, 3*time.Second) { // Let the first sync go first
		c.mu.Lock()
		ready := c.synced
		c.mu.Unlock()
		if ready {
			break
		}
	}
	for ctx.Err() == nil {
		reqCtx, cancel := context.WithTimeout(ctx, presenceEvery)
		err := c.cli.SetPresence(reqCtx, mautrix.ReqPresence{Presence: event.Presence(c.OwnPresence())})
		if code := errCode(err); code == mautrix.MUnrecognized.ErrCode || code == mautrix.MForbidden.ErrCode {
			cancel()
			log.Printf("[PRESENCE] Off on this server: %v", err)
			return
		}
		c.pollPresence(reqCtx)
		cancel()
		if !sleep(ctx, presenceEvery) {
			return
		}
	}
}

func (c *Client) pollPresence(ctx context.Context) {
	c.mu.Lock()
	var rooms []*roomData
	for _, r := range c.rooms {
		if !r.Left && !r.Invite && c.isDirect(r) {
			rooms = append(rooms, r)
		}
	}
	slices.SortFunc(rooms, func(a, b *roomData) int { return int(b.Order - a.Order) })
	var users []string
	for _, r := range rooms[:min(len(rooms), presenceRooms)] {
		if p := c.partner(r); p != "" && !slices.Contains(users, p) {
			users = append(users, p)
		}
	}
	c.mu.Unlock()
	if len(users) == 0 {
		return
	}
	states := c.Presence(ctx, users)

	c.mu.Lock()
	defer c.mu.Unlock()
	next := make(map[id.UserID]string, len(states))
	changed := len(states) != len(c.presence)
	for user, state := range states {
		next[id.UserID(user)] = state
		changed = changed || c.presence[id.UserID(user)] != state
	}
	c.presence = next
	if changed {
		c.emit()
	}
}

// --- SEARCH ---

// Hit is a message found by SearchMessages.
type Hit struct {
	RoomID   string
	RoomName string
	Msg      Message
}

// SearchMessages asks the server, and looks through the loaded messages of
// encrypted rooms, which the server cannot read. Newest first. The local
// hits also come with an error.
func (c *Client) SearchMessages(ctx context.Context, query string) ([]Hit, error) {
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 {
		return nil, nil
	}
	resp, err := c.cli.Search(ctx, &mautrix.ReqSearch{SearchTerm: query, OrderBy: "recent"})

	c.mu.Lock()
	defer c.mu.Unlock()
	var hits []Hit
	add := func(r *roomData, m Message) {
		if c.hides(&m) {
			return
		}
		hits = append(hits, Hit{RoomID: r.ID.String(), RoomName: OneLine(r.computeName(c.cli.UserID)), Msg: c.show(r, m)})
	}
	for _, r := range c.rooms {
		if !r.Encrypted || r.Left {
			continue
		}
		for m := range r.messages() {
			body := strings.ToLower(m.Body)
			missing := func(w string) bool { return !strings.Contains(body, w) }
			if !m.Pending && (m.Kind == KindText || m.Kind == KindNotice || m.Kind == KindEmote || m.Kind == KindMedia || m.Kind == KindPoll) && !slices.ContainsFunc(words, missing) {
				add(r, *m)
			}
		}
	}
	if err == nil && resp != nil {
		for _, res := range resp.Results {
			if res.Event == nil {
				continue
			}
			r := c.rooms[res.Event.RoomID]
			if r == nil || r.Left || r.Encrypted && r.find(res.Event.ID.String()) != nil {
				continue
			}
			parse(res.Event)
			if isRelation(res.Event) {
				continue // An edit: its target is a hit of its own, or outdated
			}
			if m := r.find(res.Event.ID.String()); m != nil {
				if m.Kind != KindRedacted {
					add(r, *m) // Knows about edits
				}
			} else if m, ok := c.convert(r, res.Event); ok && m.Kind != KindRedacted {
				add(r, m)
			}
		}
	}
	slices.SortStableFunc(hits, func(a, b Hit) int { return b.Msg.Time.Compare(a.Msg.Time) })
	return hits, err
}

// SearchUsers searches the user directory of the homeserver.
func (c *Client) SearchUsers(ctx context.Context, query string) ([]Member, error) {
	resp, err := c.cli.SearchUserDirectory(ctx, query, 50)
	if err != nil {
		return nil, err
	}
	var out []Member
	for _, u := range resp.Results {
		out = append(out, Member{ID: OneLine(u.UserID.String()), Name: OneLine(u.DisplayName), Avatar: string(u.AvatarURL.CUString())})
	}
	return out, nil
}
