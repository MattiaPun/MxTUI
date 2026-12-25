package matrix

import (
	"encoding/json"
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
		limited  bool
		want     string
		replaced bool
	}{
		{"append", msgs("a", "b"), msgs("c"), false, "abc", false},
		{"dedupe", msgs("a", "b"), msgs("b", "c"), false, "abc", false},
		{"gap replaces", msgs("a", "b"), msgs("x", "y"), true, "xy", true},
		{"gap overlapping merges", msgs("a", "b"), msgs("b", "c"), true, "abc", false},
	}
	for _, tt := range tests {
		got, replaced := mergeTimeline(tt.old, tt.new, tt.limited)
		if ids(got) != tt.want || replaced != tt.replaced {
			t.Errorf("%s: got %q replaced=%v, want %q replaced=%v", tt.name, ids(got), replaced, tt.want, tt.replaced)
		}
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
