package matrix

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"git.punjwani.pm/Mattia/MxTUI/internal/config"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
)

func byID(rooms []Room, roomID string) Room {
	for _, r := range rooms {
		if r.ID == roomID {
			return r
		}
	}
	return Room{}
}

func TestSpacesOf(t *testing.T) {
	c := testClient(t)
	space := func(roomID id.RoomID, children ...string) {
		raw := []string{`{"type":"m.room.create","state_key":"","sender":"@me:example.org","content":{"type":"m.space"}}`}
		for _, child := range children {
			raw = append(raw, `{"type":"m.space.child","state_key":"`+child+`","content":{"via":["example.org"]}}`)
		}
		c.applyRoom(roomID, roomUpdate{state: events(t, raw...)})
	}
	space("!top", "!sub", "!a")
	space("!sub", "!b", "!top") // Cycle
	c.applyRoom("!a", roomUpdate{})
	c.applyRoom("!b", roomUpdate{})

	rooms := c.snapshot()
	if got := byID(rooms, "!b").Spaces; len(got) != 2 || !slices.Contains(got, "!top") {
		t.Errorf("room of a subspace: spaces=%v", got)
	}
	if !byID(rooms, "!top").Space || byID(rooms, "!a").Space {
		t.Error("space flag wrong")
	}

	// Empty content removes a child
	c.applyRoom("!top", roomUpdate{state: events(t, `{"type":"m.space.child","state_key":"!a","content":{}}`)})
	if got := byID(c.snapshot(), "!a").Spaces; len(got) != 0 {
		t.Errorf("removed child still in %v", got)
	}
}

func TestTagsAndPushRules(t *testing.T) {
	c := testClient(t)
	c.applyRoom("!a", roomUpdate{})
	c.applyRoomAccountData("!a", events(t, `{"type":"m.tag","content":{"tags":{"m.favourite":{"order":0.5}}}}`))
	c.applyAccountData(events(t, `{"type":"m.push_rules","content":{"global":{
		"override":[{"rule_id":".m.rule.master","enabled":false,"actions":[]},{"rule_id":"!a","enabled":true,"actions":["dont_notify"]}],
		"room":[{"rule_id":"!a","enabled":true,"actions":[]},{"rule_id":"!b","enabled":true,"actions":[]},{"rule_id":"!c","enabled":true,"actions":["notify"]}]}}}`))
	if r := byID(c.snapshot(), "!a"); !r.Favourite || r.Notify != NotifyMuted {
		t.Errorf("favourite=%v notify=%q", r.Favourite, r.Notify)
	}
	if c.notifyLevel["!b"] != NotifyMentions || c.notifyLevel["!c"] != NotifyAll {
		t.Errorf("levels: %v", c.notifyLevel)
	}
	c.applyRoomAccountData("!a", events(t, `{"type":"m.tag","content":{"tags":{}}}`))
	if byID(c.snapshot(), "!a").Favourite {
		t.Error("untagged room is still a favourite")
	}
	c.applyRoomAccountData("!unknown", events(t, `{"type":"m.tag","content":{"tags":{}}}`))
	if len(c.snapshot()) != 1 {
		t.Error("tags of an unknown room added it to the list")
	}
}

func TestRoomInfoPowerAndOrder(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"chunk":[
			{"type":"m.room.member","state_key":"@z:x","sender":"@z:x","content":{"membership":"ban"}},
			{"type":"m.room.member","state_key":"@bob:x","sender":"@bob:x","content":{"membership":"join","displayname":"Bob"}},
			{"type":"m.room.member","state_key":"@me:example.org","sender":"@me:example.org","content":{"membership":"join"}},
			{"type":"m.room.member","state_key":"@mod:x","sender":"@mod:x","content":{"membership":"join"}}]}`)
	}))
	defer srv.Close()
	c := testClient(t)
	c.cli, _ = mautrix.NewClient(srv.URL, "@me:example.org", "tok")
	// The creator of a version 12 room is not in the power levels
	c.applyRoom(roomID, roomUpdate{state: events(t,
		`{"type":"m.room.create","state_key":"","sender":"@me:example.org","content":{"room_version":"12"}}`,
		`{"type":"m.room.power_levels","state_key":"","sender":"@me:example.org","content":{"users":{"@mod:x":50}}}`)})

	// Must survive the state file
	data, err := json.Marshal(c.rooms[roomID])
	if err != nil {
		t.Fatal(err)
	}
	var restored roomData
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatal(err)
	}
	c.rooms[roomID] = &restored

	info, err := c.RoomInfo(t.Context(), roomID.String())
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, m := range info.Members {
		order = append(order, m.ID)
	}
	if got := strings.Join(order, " "); got != "@me:example.org @mod:x @bob:x @z:x" {
		t.Errorf("order: %s", got)
	}
	if info.MyPower != math.MaxInt || !info.CanBan || info.Members[1].Power != 50 {
		t.Errorf("power: %+v", info)
	}
}

// Accepting an invite to a direct chat records it in m.direct.
func TestJoinDirectInvite(t *testing.T) {
	var saved string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/join/"):
			_, _ = io.WriteString(w, `{"room_id":"`+roomID.String()+`"}`)
		case r.Method == http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			saved = string(body)
			_, _ = io.WriteString(w, `{}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"errcode":"M_NOT_FOUND"}`)
		}
	}))
	defer srv.Close()
	c := testClient(t)
	c.cli, _ = mautrix.NewClient(srv.URL, "@me:example.org", "tok")
	c.applyRoom(roomID, roomUpdate{state: events(t,
		`{"type":"m.room.member","state_key":"@me:example.org","sender":"@bob:example.org","content":{"membership":"invite","is_direct":true}}`)})
	if r := byID(c.snapshot(), roomID.String()); !r.Invite || !r.IsDirect || r.Inviter != "@bob:example.org" {
		t.Fatalf("invite: %+v", r)
	}
	if _, err := c.Join(t.Context(), roomID.String()); err != nil {
		t.Fatal(err)
	}
	if saved != `{"@bob:example.org":["`+roomID.String()+`"]}` {
		t.Errorf("m.direct = %s", saved)
	}
}

// Names, topics and messages of others must not reach the terminal with
// escape sequences in them.
func TestRemoteTextIsClean(t *testing.T) {
	c := testClient(t)
	const evil = `\u001b]0;x\u0007\u001b[2J\r\u009b5m`
	c.applyRoom(roomID, roomUpdate{state: events(t,
		`{"type":"m.room.name","state_key":"","content":{"name":"room`+evil+`\nb"}}`,
		`{"type":"m.room.topic","state_key":"","content":{"topic":"topic`+evil+`"}}`,
		`{"type":"m.room.member","state_key":"@bob:x","sender":"@bob:x","content":{"membership":"join","displayname":"Bob`+evil+`"}}`),
		Timeline: events(t,
			`{"type":"m.room.message","event_id":"$1","sender":"@bob:x","content":{"msgtype":"m.text","body":"one`+evil+`\ntwo\tthree"}}`,
			`{"type":"m.reaction","event_id":"$2","sender":"@bob:x","content":{"m.relates_to":{"rel_type":"m.annotation","event_id":"$1","key":"k`+evil+`"}}}`)})
	r, msgs := byID(c.snapshot(), roomID.String()), c.Timeline(roomID.String())
	if len(msgs) != 1 || len(msgs[0].Reactions) != 1 {
		t.Fatalf("timeline: %+v", msgs)
	}
	if r.Name != "room]0;x[2J 5m b" || msgs[0].Body != "one]0;x[2J5m\ntwo\tthree" {
		t.Errorf("name=%q body=%q", r.Name, msgs[0].Body)
	}
	for _, s := range []string{r.Name, r.Topic, msgs[0].SenderName, msgs[0].Body, msgs[0].Reactions[0].Key} {
		if strings.ContainsAny(s, "\x1b\x07\r\u009b") {
			t.Errorf("control characters left in %q", s)
		}
	}
}

func TestDirectoryOfOtherServer(t *testing.T) {
	var asked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req mautrix.ReqPublicRooms
		_ = json.NewDecoder(r.Body).Decode(&req)
		asked = r.URL.Query().Get("server") + "|" + req.Filter.GenericSearchTerm
		_, _ = w.Write([]byte(`{"chunk":[{"room_id":"!v12","name":"Rust","canonical_alias":"#rust:matrix.org"}]}`))
	}))
	defer srv.Close()
	c, err := New(config.Account{Homeserver: srv.URL, UserID: "@me:example.org", AccessToken: "x"}, func(any) {})
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ query, asked, via string }{
		{"rust  lang", "|rust lang", ""},
		{"server:matrix.org rust", "matrix.org|rust", "matrix.org"},
		{"rust server:matrix.org", "matrix.org|rust", "matrix.org"},
		{"server:matrix.org", "matrix.org|", "matrix.org"},
		{"server: rust", "|rust", ""},
	} {
		rooms, err := c.Directory(context.Background(), tt.query)
		if err != nil || len(rooms) != 1 {
			t.Fatalf("%q: %+v %v", tt.query, rooms, err)
		}
		if via := strings.Join(rooms[0].Via, " "); asked != tt.asked || via != tt.via {
			t.Errorf("%q asked %q, joins via %q", tt.query, asked, via)
		}
	}
}
