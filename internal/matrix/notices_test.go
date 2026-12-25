package matrix

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"git.punjwani.pm/Mattia/MxTUI/internal/config"
	"maunium.net/go/mautrix/crypto/olm"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

const testRules = `{"type":"m.push_rules","content":{"global":{
	"override":[
		{"rule_id":".m.rule.master","enabled":false,"actions":[]},
		{"rule_id":"!muted:example.org","enabled":true,"actions":[],"conditions":[{"kind":"event_match","key":"room_id","pattern":"!muted:example.org"}]},
		{"rule_id":".m.rule.is_user_mention","enabled":true,"actions":["notify",{"set_tweak":"highlight"}],"conditions":[{"kind":"event_property_contains","key":"content.m\\.mentions.user_ids","value":"@me:example.org"}]}],
	"room":[{"rule_id":"!quiet:example.org","enabled":true,"actions":[]}],
	"underride":[{"rule_id":".m.rule.message","enabled":true,"actions":["notify"],"conditions":[{"kind":"event_match","key":"type","pattern":"m.room.message"}]}]}}}`

const mentionMe = `,"m.mentions":{"user_ids":["@me:example.org"]}`

func TestNotices(t *testing.T) {
	c := testClient(t)
	c.applyAccountData(events(t, testRules))
	batch := func(room event.Event, raw ...string) int {
		before := len(c.notices)
		c.applyRoom(room.RoomID, roomUpdate{Timeline: events(t, raw...)})
		return len(c.notices) - before
	}
	room := event.Event{RoomID: roomID}
	quiet, muted := event.Event{RoomID: "!quiet:example.org"}, event.Event{RoomID: "!muted:example.org"}

	batch(room, textEvent("$0", "bob", 1000, "old", ""))
	if batch(room, textEvent("$1", "bob", 2000, "offline", "")) != 0 {
		t.Error("notice before the first sync was in")
	}
	c.synced = true
	if batch(event.Event{RoomID: "!new:example.org"}, textEvent("$h", "bob", 9000, "history", "")) != 0 {
		t.Error("notice for the history of a new room")
	}
	if batch(room, textEvent("$2", "bob", 3000, "news", "")) != 1 || c.notices[0].Highlight || c.notices[0].Msg.Body != "news" {
		t.Errorf("plain message: %+v", c.notices)
	}
	if batch(room, textEvent("$3", "bob", 4000, "hey", mentionMe)) != 1 || !c.notices[1].Highlight {
		t.Errorf("mention: %+v", c.notices)
	}
	for what, raw := range map[string]string{
		"own message":  textEvent("$4", "me", 5000, "mine", ""),
		"resent":       textEvent("$2", "bob", 3000, "news", ""),
		"edit":         textEvent("$6", "bob", 6000, "* x", `,"m.new_content":{"msgtype":"m.text","body":"x"},"m.relates_to":{"rel_type":"m.replace","event_id":"$2"}`),
		"verification": `{"type":"m.room.message","event_id":"$7","sender":"@bob:example.org","origin_server_ts":7000,"content":{"msgtype":"m.key.verification.request","body":"verify","to":"@me:example.org"}}`,
	} {
		if batch(room, raw) != 0 {
			t.Errorf("notice for: %s", what)
		}
	}

	for _, r := range []event.Event{quiet, muted} {
		batch(r, textEvent("$q0", "bob", 1000, "old", ""))
		if batch(r, textEvent("$q1", "bob", 2000, "chat", "")) != 0 {
			t.Errorf("notice in %s", r.RoomID)
		}
	}
	if batch(quiet, textEvent("$q2", "bob", 3000, "hey", mentionMe)) != 1 {
		t.Error("mention missed in a room with mentions only")
	}
	if batch(muted, textEvent("$q2", "bob", 3000, "hey", mentionMe)) != 0 {
		t.Error("mention in a muted room")
	}
	for i := range 2 * maxNotices {
		c.notice(Notice{RoomID: strings.Repeat("x", i)})
	}
	if len(c.notices) != maxNotices {
		t.Errorf("%d notices wait", len(c.notices))
	}
}

func TestNewsByPosition(t *testing.T) {
	c := testClient(t)
	c.applyAccountData(events(t, testRules))
	c.synced = true
	add := func(raw ...string) { c.applyRoom(roomID, roomUpdate{Timeline: events(t, raw...)}) }
	want := func(when string, n int) {
		t.Helper()
		if len(c.notices) != n {
			t.Errorf("%s: %d notices, want %d", when, len(c.notices), n)
		}
	}
	const react = `{"type":"m.reaction","event_id":"$re","sender":"@bob:example.org","origin_server_ts":9000,"content":{"m.relates_to":{"rel_type":"m.annotation","event_id":"$1","key":"+1"}}}`
	add(textEvent("$root", "bob", 5000, "root", ""))
	want("history", 0)
	add(textEvent("$1", "bob", 5000, "same time", ""), textEvent("$2", "bob", 4000, "slow clock", inThread("$root")))
	add(textEvent("$3", "bob", 3000, "slower clock", inThread("$root")), react)
	want("news", 3)
	// A larger timeline limit sends it all again, with older messages
	add(textEvent("$old", "bob", 100, "old", ""), textEvent("$root", "bob", 5000, "root", ""), textEvent("$1", "bob", 5000, "same time", ""), react, textEvent("$4", "bob", 3500, "new", ""))
	want("resent", 4)
	if n := c.rooms[roomID].find("$root").ThreadCount; n != 2 {
		t.Errorf("thread count %d", n)
	}
	c.rooms[roomID].LastEvent = "" // State of an older version
	add(textEvent("$5", "bob", 8000, "before", ""), textEvent("$6", "bob", 9500, "after", ""))
	want("without a known event", 5)
}

func TestInviteNotice(t *testing.T) {
	c := testClient(t)
	invite := func(room string, noNews bool) {
		c.applyRoom(roomID+"x", roomUpdate{})
		c.applyRoom(event.Event{RoomID: "!" + roomID}.RoomID, roomUpdate{noNews: noNews, state: events(t,
			`{"type":"m.room.name","state_key":"","sender":"@bob:example.org","content":{"name":"`+room+`"}}`,
			`{"type":"m.room.member","state_key":"@me:example.org","sender":"@bob:example.org","content":{"membership":"invite"}}`)})
	}
	c.synced = true
	invite("a", true)
	if len(c.notices) != 0 {
		t.Error("notice for an invite that a larger window brought")
	}
	delete(c.rooms, "!"+roomID)
	invite("b", false)
	invite("b", false)
	if len(c.notices) != 1 || c.notices[0].RoomName != "b" || c.notices[0].Msg.SenderName != "bob" {
		t.Errorf("notices: %+v", c.notices)
	}
}

func TestWindowGrowth(t *testing.T) {
	c := testClient(t)
	c.slide.request()
	c.applySliding(&ssResponse{Pos: "1"})
	if c.slide.got != slidingPageSize-1 {
		t.Fatalf("got %d", c.slide.got)
	}
	c.slide.end += slidingPageSize
	c.slide.request()
	invite := map[string]ssRoom{"!i:example.org": {Initial: true, InviteState: events(t,
		`{"type":"m.room.member","state_key":"@me:example.org","sender":"@bob:example.org","content":{"membership":"invite"}}`)}}
	resp := &ssResponse{Pos: "2"}
	resp.Rooms = map[id.RoomID]ssRoom{"!i:example.org": invite["!i:example.org"]}
	c.applySliding(resp)
	if len(c.notices) != 0 {
		t.Error("old invite announced")
	}
	resp.Rooms = map[id.RoomID]ssRoom{"!j:example.org": invite["!i:example.org"]}
	c.applySliding(resp)
	if len(c.notices) != 1 {
		t.Error("new invite not announced")
	}
}

func TestMentionsInEncryptedRoom(t *testing.T) {
	c := testClient(t)
	c.applyAccountData(events(t, testRules))
	c.applyRoom(roomID, roomUpdate{state: events(t, `{"type":"m.room.encryption","state_key":"","content":{"algorithm":"m.megolm.v1.aes-sha2"}}`),
		Timeline: events(t, textEvent("$0", "bob", 1000, "old", ""))})
	mention := func(id string, ts int) {
		c.applyRoom(roomID, roomUpdate{Unread: new(int), Timeline: events(t, textEvent(id, "bob", ts, "hey", mentionMe))})
	}
	receipt := func(kind string, ts string) {
		c.applyEphemeral(roomID, events(t, `{"type":"m.receipt","content":{"$x":{"`+kind+`":{"@me:example.org":{"ts":`+ts+`}}}}}`)[0])
	}
	want := func(when string, n int) {
		t.Helper()
		if got := c.snapshot()[0].Highlight; got != n {
			t.Errorf("%s: %d highlights, want %d", when, got, n)
		}
	}
	mention("$1", 2000)
	want("mention", 1)
	receipt("m.read", "1500")
	want("older receipt", 1)
	receipt("m.read.private", "2500")
	want("read elsewhere", 0)
	mention("$2", 2400) // Slow clock of the sender
	want("mention after the receipt", 1)
	receipt("m.read", "2600")
	mention("$3", 3000)
	c.applyRoom(roomID, roomUpdate{Timeline: events(t, textEvent("$4", "me", 4000, "yes?", ""))})
	want("answered elsewhere", 0)
}

func TestSearchMessages(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"search_categories":{"room_events":{"count":3,"results":[
			{"result":{"room_id":"!r:example.org",`+textEvent("$old", "bob", 500, "deploy v1", "")[1:]+`},
			{"result":{"room_id":"!r:example.org",`+textEvent("$gone", "bob", 600, "deploy x", "")[1:]+`},
			{"result":{"room_id":"!r:example.org","unsigned":{"redacted_because":{"type":"m.room.redaction","event_id":"$r"}},"type":"m.room.message","event_id":"$del","sender":"@bob:example.org","origin_server_ts":650,"content":{}}},
			{"result":{"room_id":"!unknown:example.org",`+textEvent("$u", "bob", 700, "deploy", "")[1:]+`}]}}}`)
	}))
	defer srv.Close()
	c, err := New(config.Account{Homeserver: srv.URL, UserID: "@me:example.org", AccessToken: "x"}, func(any) {})
	if err != nil {
		t.Fatal(err)
	}
	c.applyRoom(roomID, roomUpdate{Timeline: events(t, textEvent("$gone", "bob", 600, "deploy x", ""),
		`{"type":"m.room.redaction","event_id":"$x","sender":"@bob:example.org","origin_server_ts":5000,"redacts":"$gone","content":{}}`)})
	c.applyRoom("!e:example.org", roomUpdate{state: events(t, `{"type":"m.room.encryption","state_key":"","content":{}}`),
		Timeline: events(t, textEvent("$e1", "bob", 900, "Deploy the secret", ""), textEvent("$e2", "bob", 950, "other", ""))})
	hits, err := c.SearchMessages(context.Background(), " deploy ")
	if err != nil || len(hits) != 2 || hits[0].Msg.ID != "$e1" || hits[1].Msg.ID != "$old" {
		t.Errorf("hits %+v, %v", hits, err)
	}
	if hits, _ := c.SearchMessages(context.Background(), " "); hits != nil {
		t.Error("empty search found something")
	}
	srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if hits, err := c.SearchMessages(ctx, "secret"); err == nil || len(hits) != 1 {
		t.Errorf("offline: %d hits, %v", len(hits), err)
	}
}

func TestLateNotice(t *testing.T) {
	c := testClient(t)
	withMachine(t, c)
	c.applyAccountData(events(t, testRules))
	c.applyRoom(roomID, roomUpdate{Timeline: events(t, textEvent("$0", "bob", 500, "old", ""))})
	sess, _ := olm.NewOutboundGroupSession()
	key := sess.Key()
	c.applyRoom(roomID, roomUpdate{Timeline: []*event.Event{megolm(t, sess, "$offline", "sent while closed")}})
	c.synced = true
	fresh := megolm(t, sess, "$fresh", "news")
	fresh.Timestamp = 2000
	c.applyRoom(roomID, roomUpdate{Timeline: []*event.Event{fresh}})
	if len(c.notices) != 0 {
		t.Errorf("notice for an unreadable message: %+v", c.notices)
	}
	lateKey(t, c, sess, key)
	if len(c.notices) != 1 || c.notices[0].Msg.Body != "news" || len(c.rooms[roomID].late) != 0 {
		t.Errorf("notices %+v, still waiting %v", c.notices, c.rooms[roomID].late)
	}
}

// A message in a room that was not loaded brings the room into the window.
func TestNewsInUnknownRoom(t *testing.T) {
	one, none := 1, 0
	for what, tc := range map[string]struct {
		synced, noNews bool
		unread         *int
		want           int
	}{
		"new message":   {true, false, &one, 1},
		"read":          {true, false, &none, 0},
		"larger window": {true, true, &one, 0},
		"first sync":    {false, false, &one, 0},
	} {
		c := testClient(t)
		c.applyAccountData(events(t, testRules))
		c.synced = tc.synced
		c.applyRoom(roomID, roomUpdate{Unread: tc.unread, noNews: tc.noNews,
			Timeline: events(t, textEvent("$1", "bob", 1000, "old", mentionMe), textEvent("$2", "bob", 2000, "new", mentionMe))})
		if len(c.notices) != tc.want || tc.want == 1 && c.notices[0].Msg.ID != "$2" {
			t.Errorf("%s: %+v", what, c.notices)
		}
	}
}

func TestClockAhead(t *testing.T) {
	c := testClient(t)
	c.applyRoom(roomID, roomUpdate{Timeline: events(t, textEvent("$1", "bob", 1<<50, "from the future", ""))})
	if now := time.Now().UnixMilli(); c.rooms[roomID].Order > now {
		t.Error("the room stays on top until that time")
	}
}

func TestReadAt(t *testing.T) {
	c := testClient(t)
	c.applyRoom(roomID, roomUpdate{Timeline: events(t, textEvent("$1", "bob", 1000, "hi", ""))})
	if at := c.ReadAt(roomID.String()); at != 0 {
		t.Errorf("never read: %d", at)
	}
	c.applyEphemeral(roomID, events(t, `{"type":"m.receipt","content":{"$1":{"m.read.private":{"@me:example.org":{"ts":1500}}}}}`)[0])
	if at := c.ReadAt(roomID.String()); at != 1500 {
		t.Errorf("read at %d", at)
	}
	if at := c.ReadAt("!gone:example.org"); at != 0 {
		t.Errorf("unknown room: %d", at)
	}
}
