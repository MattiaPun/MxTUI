package matrix

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func testClient(t *testing.T) *Client {
	t.Helper()
	cli, err := mautrix.NewClient("https://example.org", "@me:example.org", "tok")
	if err != nil {
		t.Fatal(err)
	}
	return &Client{cli: cli, rooms: map[id.RoomID]*roomData{}, direct: map[id.RoomID]bool{}, changed: map[string]bool{}, gaps: map[string]bool{}, notify: make(chan struct{}, 1)}
}

func events(t *testing.T, raw ...string) []*event.Event {
	t.Helper()
	var out []*event.Event
	for _, r := range raw {
		var evt event.Event
		if err := json.Unmarshal([]byte(r), &evt); err != nil {
			t.Fatal(err)
		}
		out = append(out, &evt)
	}
	return out
}

const roomID = id.RoomID("!r:example.org")

func TestApplyRoomTimeline(t *testing.T) {
	c := testClient(t)
	c.applyRoom(roomID, roomUpdate{
		state: events(t,
			`{"type":"m.room.name","state_key":"","content":{"name":"dev"}}`,
			`{"type":"m.room.member","state_key":"@bob:example.org","content":{"membership":"join","displayname":"Bob"}}`,
		),
		Timeline: events(t,
			`{"type":"m.room.message","event_id":"$1","sender":"@bob:example.org","origin_server_ts":1000,"content":{"msgtype":"m.text","body":"hello"}}`,
			`{"type":"m.room.message","event_id":"$2","sender":"@bob:example.org","origin_server_ts":2000,"content":{"msgtype":"m.text","body":"* fixed","m.new_content":{"msgtype":"m.text","body":"fixed"},"m.relates_to":{"rel_type":"m.replace","event_id":"$1"}}}`,
			`{"type":"m.room.message","event_id":"$3","sender":"@bob:example.org","origin_server_ts":3000,"content":{"msgtype":"m.emote","body":"waves"}}`,
			`{"type":"m.room.redaction","event_id":"$4","sender":"@bob:example.org","origin_server_ts":4000,"redacts":"$3","content":{}}`,
			`{"type":"m.reaction","event_id":"$5","sender":"@bob:example.org","origin_server_ts":5000,"content":{"m.relates_to":{"rel_type":"m.annotation","event_id":"$1","key":"+1"}}}`,
			`{"type":"m.room.member","event_id":"$6","sender":"@carol:example.org","state_key":"@carol:example.org","origin_server_ts":6000,"content":{"membership":"join","displayname":"Carol"}}`,
		),
	})

	got := c.Timeline(roomID.String())
	if len(got) != 3 {
		t.Fatalf("got %d messages, want 3: %+v", len(got), got)
	}
	if got[0].Body != "fixed" || !got[0].Edited || got[0].SenderName != "Bob" {
		t.Errorf("edit not applied: %+v", got[0])
	}
	if got[1].Kind != KindRedacted {
		t.Errorf("redaction not applied: %+v", got[1])
	}
	if got[2].Kind != KindState || got[2].Body != "Carol joined" {
		t.Errorf("membership line: %+v", got[2])
	}

	rooms := c.snapshot()
	if len(rooms) != 1 || rooms[0].Name != "dev" || rooms[0].Order != 6000 {
		t.Errorf("room snapshot: %+v", rooms)
	}
}

func TestOwnMembership(t *testing.T) {
	c := testClient(t)
	c.applyRoom(roomID, roomUpdate{state: events(t,
		`{"type":"m.room.member","state_key":"@me:example.org","sender":"@bob:example.org","content":{"membership":"invite"}}`)})
	if rooms := c.snapshot(); len(rooms) != 1 || !rooms[0].Invite {
		t.Fatalf("invite not shown: %+v", rooms)
	}
	c.applyRoom(roomID, roomUpdate{Timeline: events(t,
		`{"type":"m.room.member","event_id":"$j","state_key":"@me:example.org","sender":"@me:example.org","origin_server_ts":1,"content":{"membership":"leave"}}`)})
	if rooms := c.snapshot(); len(rooms) != 0 {
		t.Fatalf("left room still listed: %+v", rooms)
	}
}

func TestMergeTimeline(t *testing.T) {
	msgs := func(ids ...string) []Message {
		var out []Message
		for _, i := range ids {
			out = append(out, Message{ID: i})
		}
		return out
	}
	ids := func(m []Message) string {
		s := ""
		for _, x := range m {
			s += x.ID
		}
		return s
	}

	tests := []struct {
		name     string
		old, new []Message
		want     string
		older    bool
	}{
		{"append", msgs("a", "b"), msgs("c"), "abc", false},
		{"dedupe", msgs("a", "b"), msgs("b", "c"), "abc", false},
		{"older first", msgs("c"), msgs("a", "b", "c", "d"), "abcd", true},
		{"fills a hole", msgs("a", "c"), msgs("a", "b", "c"), "abc", false},
		{"empty", nil, msgs("a", "b"), "ab", true},
	}
	for _, tt := range tests {
		got, older := mergeTimeline(tt.old, tt.new)
		if ids(got) != tt.want || older != tt.older {
			t.Errorf("%s: got %q older=%v, want %q older=%v", tt.name, ids(got), older, tt.want, tt.older)
		}
	}
}

func loaded(c *Client) string {
	var ids []string
	for _, m := range c.Timeline(roomID.String()) {
		ids = append(ids, m.ID)
	}
	return strings.Join(ids, " ")
}

// msgAt is a text message; its number is also its time.
func msgAt(n int) string {
	id := fmt.Sprint("$", n)
	return textEvent(id, "bob", n*1000, id, "")
}

const reactionAt5 = `{"type":"m.reaction","event_id":"$r","sender":"@bob:example.org","origin_server_ts":5500,"content":{"m.relates_to":{"rel_type":"m.annotation","event_id":"$5","key":"+1"}}}`

// A limited batch with nothing we know is a gap, also when it only brings a
// reaction. Opening the room then fills it in the right order.
func TestGapWithOnlyRelation(t *testing.T) {
	c := testClient(t)
	c.applyRoom(roomID, roomUpdate{Timeline: events(t, msgAt(1), msgAt(2))})
	c.applyRoom(roomID, roomUpdate{limited: true, PrevBatch: "gap", Timeline: events(t, reactionAt5)})
	c.applyRoom(roomID, roomUpdate{Timeline: events(t, msgAt(6))})
	if got := loaded(c); got != "$6" || c.rooms[roomID].PrevBatch == "" {
		t.Errorf("after the gap: %s, prev_batch %q", got, c.rooms[roomID].PrevBatch)
	}
	c.applyRoom(roomID, roomUpdate{limited: true, PrevBatch: "before2", Timeline: events(t, msgAt(2), msgAt(3), msgAt(4), msgAt(5), reactionAt5, msgAt(6))})
	if got := loaded(c); got != "$2 $3 $4 $5 $6" || c.rooms[roomID].PrevBatch != "before2" {
		t.Errorf("opened: %s, prev_batch %q", got, c.rooms[roomID].PrevBatch)
	}
	if n := len(c.Timeline(roomID.String())[3].Reactions); n != 1 {
		t.Errorf("%d reactions, want 1", n)
	}
}

// Our own message is in the buffer before sync brings what came before it.
func TestOwnMessageDoesNotHideGap(t *testing.T) {
	c := testClient(t)
	c.applyRoom(roomID, roomUpdate{Timeline: events(t, msgAt(1), msgAt(2))})
	c.echo(roomID, Message{ID: "txn", Sender: "@me:example.org", Pending: true})
	c.confirmEcho(roomID, "txn", "$9")
	// Also when MxTUI restarts in between
	data, err := json.Marshal(c.rooms[roomID])
	if err != nil {
		t.Fatal(err)
	}
	c.rooms[roomID] = &roomData{}
	if err := json.Unmarshal(data, c.rooms[roomID]); err != nil {
		t.Fatal(err)
	}
	c.applyRoom(roomID, roomUpdate{limited: true, PrevBatch: "before9", Timeline: events(t, msgAt(9))})
	if got := loaded(c); got != "$9" || c.rooms[roomID].PrevBatch != "before9" {
		t.Errorf("timeline %s, prev_batch %q: 3 to 8 can never load", got, c.rooms[roomID].PrevBatch)
	}
}

func pageServer(t *testing.T, c *Client, body string, meanwhile func()) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		meanwhile()
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	c.cli.HomeserverURL, _ = url.Parse(srv.URL)
}

func TestPaginateDuringGap(t *testing.T) {
	c := testClient(t)
	pageServer(t, c, `{"chunk":[`+msgAt(9)+`,`+msgAt(8)+`],"start":"a","end":"before8"}`, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.applyRoom(roomID, roomUpdate{limited: true, PrevBatch: "before90", Timeline: events(t, msgAt(90))})
	})
	c.applyRoom(roomID, roomUpdate{limited: true, PrevBatch: "before10", Timeline: events(t, msgAt(10))})
	if more, err := c.Paginate(context.Background(), roomID.String()); err != nil || !more {
		t.Fatal(more, err)
	}
	if got := loaded(c); got != "$90" || c.rooms[roomID].PrevBatch != "before90" {
		t.Errorf("timeline %s, prev_batch %q: 10 to 89 can never load", got, c.rooms[roomID].PrevBatch)
	}
}

// The state of a history page is that of back then.
func TestPaginateKeepsMembers(t *testing.T) {
	c := testClient(t)
	member := func(user, membership, name string) string {
		return `{"type":"m.room.member","state_key":"@` + user + `:example.org","sender":"@` + user + `:example.org","content":{"membership":"` + membership + `","displayname":"` + name + `"}}`
	}
	pageServer(t, c, `{"chunk":[`+msgAt(1)+`],"start":"a","end":"b","state":[`+
		member("me", "leave", "Me")+`,`+member("bob", "join", "Old Bob")+`,`+member("gone", "join", "Gone")+`]}`, func() {})
	c.applyRoom(roomID, roomUpdate{PrevBatch: "p", Timeline: events(t, msgAt(5)),
		state: events(t, member("me", "join", "Me"), member("bob", "join", "Bob"))})
	if _, err := c.Paginate(context.Background(), roomID.String()); err != nil {
		t.Fatal(err)
	}
	r := c.rooms[roomID]
	if r.Left {
		t.Error("a joined room left the list after scrolling up")
	}
	if bob, gone := r.displayName("@bob:example.org"), r.displayName("@gone:example.org"); bob != "Bob" || gone != "Gone" {
		t.Errorf("names %q and %q", bob, gone)
	}
}

// A new connection lists the rooms we are still in, and nothing about others.
func TestRoomLeftElsewhereGoes(t *testing.T) {
	list := func(count int, rooms ...id.RoomID) *ssResponse {
		var resp ssResponse
		if err := json.Unmarshal([]byte(fmt.Sprintf(`{"pos":"1","lists":{"all":{"count":%d}}}`, count)), &resp); err != nil {
			t.Fatal(err)
		}
		resp.Rooms = map[id.RoomID]ssRoom{}
		for _, r := range rooms {
			resp.Rooms[r] = ssRoom{Initial: true}
		}
		return &resp
	}
	for _, tt := range []struct {
		name  string
		fresh bool
		resp  *ssResponse
		want  int
	}{
		{"new connection", true, list(1, "!a"), 1},
		{"list longer than the window", true, list(500, "!a"), 2},
		{"rooms missing in the response", true, list(2, "!a"), 2},
		{"old connection", false, list(1, "!a"), 2},
	} {
		c := testClient(t)
		c.room("!a")
		c.room("!left")
		c.slide.request()
		if tt.fresh {
			c.slide.seen = map[id.RoomID]bool{}
		}
		c.applySliding(tt.resp)
		if len(c.rooms) != tt.want {
			t.Errorf("%s: %d rooms, want %d", tt.name, len(c.rooms), tt.want)
		}
	}

	c := testClient(t)
	c.room("!left")
	resp := &mautrix.RespSync{}
	resp.Rooms.Join = map[id.RoomID]*mautrix.SyncJoinedRoom{"!a": {}}
	if c.applyV2(resp, false); len(c.rooms) != 2 {
		t.Errorf("/sync v2: %d rooms, want 2", len(c.rooms))
	}
	if c.applyV2(resp, true); len(c.rooms) != 1 {
		t.Errorf("initial /sync v2: %d rooms, want 1", len(c.rooms))
	}
}

func TestLateSendMakesNoRoom(t *testing.T) {
	c := testClient(t)
	c.echo("!gone:x", Message{ID: "txn", Pending: true})
	c.confirmEcho("!gone:x", "txn", "$1")
	c.confirmUpload("!gone:x", "txn", "$1", nil)
	if _, err := c.Paginate(context.Background(), "!gone:x"); err != nil || len(c.rooms) != 0 {
		t.Errorf("%d rooms (%v), want none", len(c.rooms), err)
	}
}

// Reading a message leaves the mentions that came after it.
func TestMarkReadKeepsNewerMentions(t *testing.T) {
	c := testClient(t)
	pageServer(t, c, `{}`, func() {})
	c.applyRoom(roomID, roomUpdate{Timeline: events(t, msgAt(1), msgAt(9))})
	r := c.rooms[roomID]
	r.Mentions, r.MentionAt = 1, 99_000 // The sender's clock is ahead
	if err := c.MarkRead(context.Background(), roomID.String(), "$1"); err != nil || r.Mentions != 1 {
		t.Errorf("%d mentions left (%v), want 1", r.Mentions, err)
	}
	if err := c.MarkRead(context.Background(), roomID.String(), "$9"); err != nil || r.Mentions != 0 {
		t.Errorf("%d mentions left (%v), want none", r.Mentions, err)
	}
}

func TestSlidingRequestWindow(t *testing.T) {
	var s slidingState
	req := s.request()
	if req.Lists["all"].Ranges[0] != [2]int{0, slidingPageSize - 1} || req.RoomSubscriptions != nil {
		t.Fatalf("first request: %+v", req)
	}
	s.open = roomID
	s.end += slidingPageSize
	req = s.request()
	if req.Lists["all"].Ranges[0][1] != 2*slidingPageSize-1 {
		t.Errorf("window did not grow: %+v", req.Lists["all"].Ranges)
	}
	if req.RoomSubscriptions[roomID].TimelineLimit != openRoomTimeline {
		t.Errorf("open room not subscribed: %+v", req.RoomSubscriptions)
	}
}

func TestLoadAllRooms(t *testing.T) {
	c := testClient(t)
	c.mode, c.slide.end, c.slide.count = ModeSliding, slidingPageSize-1, 250
	c.LoadAllRooms()
	if got := c.slide.request().Lists["all"].Ranges[0]; got != [2]int{0, 249} {
		t.Errorf("window %v, want every room", got)
	}
	c.mode, c.slide.end = ModeV2, slidingPageSize-1
	c.LoadAllRooms()
	if c.slide.end != slidingPageSize-1 {
		t.Errorf("/sync v2 has every room already, end=%d", c.slide.end)
	}
}
