package matrix

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"git.punjwani.pm/Mattia/MxTUI/internal/config"
)

// stateServer keeps one state event, as the server of the room does. It
// starts without one when content is empty.
func stateServer(t *testing.T, eventType, content string) (c *Client, state func() string, sent func() int) {
	t.Helper()
	puts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case !strings.Contains(r.URL.Path, "/state/"+eventType):
			http.NotFound(w, r)
		case r.Method == http.MethodPut:
			data, _ := io.ReadAll(r.Body)
			content = string(data)
			puts++
			_, _ = fmt.Fprint(w, `{"event_id":"$state"}`)
		case content == "":
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprint(w, `{"errcode":"M_NOT_FOUND","error":"no state"}`)
		default:
			_, _ = fmt.Fprint(w, content)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := New(config.Account{Homeserver: srv.URL, UserID: "@me:example.org", AccessToken: "x"}, func(any) {})
	if err != nil {
		t.Fatal(err)
	}
	return c, func() string { return content }, func() int { return puts }
}

func TestPin(t *testing.T) {
	c, state, sent := stateServer(t, "m.room.pinned_events", "")
	ctx := context.Background()
	for _, step := range []struct {
		event string
		on    bool
		want  string
	}{
		{"$a", true, "$a"}, {"$b", true, "$a $b"}, {"$b", true, "$a $b"}, {"$a", false, "$b"}, {"$b", false, ""},
	} {
		if err := c.Pin(ctx, roomID.String(), step.event, step.on); err != nil {
			t.Fatal(err)
		}
		var got struct{ Pinned []string }
		if err := json.Unmarshal([]byte(state()), &got); err != nil || got.Pinned == nil || strings.Join(got.Pinned, " ") != step.want {
			t.Errorf("%s %v: %s, want %q", step.event, step.on, state(), step.want)
		}
	}
	if sent() != 4 {
		t.Errorf("%d events sent: pinning twice needs none", sent())
	}
}

func TestPinnedList(t *testing.T) {
	c, _, _ := stateServer(t, "", "")
	c.applyRoom(roomID, roomUpdate{Timeline: events(t, textEvent("$1", "bob", 1000, "one", ""),
		`{"type":"m.room.pinned_events","event_id":"$p","sender":"@bob:example.org","state_key":"","origin_server_ts":2000,"content":{"pinned":["$gone","$1"]}}`)})
	if got := c.snapshot()[0].Pinned; strings.Join(got, " ") != "$gone $1" {
		t.Errorf("room: %v", got)
	}
	if msgs := c.Timeline(roomID.String()); len(msgs) != 2 || msgs[1].Kind != KindState || !strings.Contains(msgs[1].Body, "changed the pinned messages") {
		t.Errorf("state line: %+v", msgs)
	}
	msgs := c.Pinned(context.Background(), roomID.String())
	if timelineIDs(msgs) != "$1 $gone" || msgs[0].Body != "one" || msgs[1].Sender != "" || msgs[1].Body == "" {
		t.Errorf("list: %+v", msgs)
	}
}

func TestTombstone(t *testing.T) {
	c := testClient(t)
	c.applyRoom(roomID, roomUpdate{Timeline: events(t,
		`{"type":"m.room.tombstone","event_id":"$t","sender":"@bob:other.org","state_key":"","origin_server_ts":2000,"content":{"body":"moved","replacement_room":"!new"}}`)})
	if r := c.snapshot()[0]; r.Replacement != "!new" || r.ReplacementVia != "other.org" {
		t.Errorf("room: %+v", r)
	}
	if msgs := c.Timeline(roomID.String()); len(msgs) != 1 || !strings.Contains(msgs[0].Body, "replaced this room") {
		t.Errorf("state line: %+v", msgs)
	}
	c = testClient(t)
	c.applyRoom(roomID, roomUpdate{state: events(t,
		`{"type":"m.room.tombstone","sender":"@bob:other.org","state_key":"","content":{"replacement_room":"`+roomID.String()+`"}}`)})
	if r := c.snapshot()[0]; r.Replacement != "" {
		t.Errorf("a room that replaces itself: %+v", r)
	}
}

func TestSetRole(t *testing.T) {
	c, state, _ := stateServer(t, "m.room.power_levels",
		`{"users":{"@me:example.org":100,"@bob:example.org":50},"users_default":10,"org.custom":{"x":9007199254740991},"events":{"m.room.name":50}}`)
	c.applyRoom(roomID, roomUpdate{})
	ctx := context.Background()
	if err := c.SetRole(ctx, roomID.String(), "@carol:example.org", 50); err != nil {
		t.Fatal(err)
	}
	if err := c.SetRole(ctx, roomID.String(), "@bob:example.org", 10); err != nil {
		t.Fatal(err)
	}
	if want := `{"events":{"m.room.name":50},"org.custom":{"x":9007199254740991},"users":{"@carol:example.org":50,"@me:example.org":100},"users_default":10}`; !sameJSON(t, state(), want) {
		t.Errorf("sent %s", state())
	}
	if pl := c.rooms[roomID].Power; pl.GetUserLevel("@carol:example.org") != 50 || pl.GetUserLevel("@bob:example.org") != 10 {
		t.Errorf("not known here yet: %+v", pl.Users)
	}
	c, _, sent := stateServer(t, "m.room.power_levels", "")
	if err := c.SetRole(ctx, roomID.String(), "@bob:example.org", 50); err == nil || sent() != 0 {
		t.Error("made up power levels for a room without them")
	}
}

func sameJSON(t *testing.T, a, b string) bool {
	t.Helper()
	norm := func(s string) string {
		dec := json.NewDecoder(strings.NewReader(s))
		dec.UseNumber() // The exact digits
		var v any
		if err := dec.Decode(&v); err != nil {
			t.Fatal(err)
		}
		out, _ := json.Marshal(v)
		return string(out)
	}
	return norm(a) == norm(b)
}
