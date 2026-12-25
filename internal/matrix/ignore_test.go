package matrix

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"git.punjwani.pm/Mattia/MxTUI/internal/config"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

const (
	ignoreBob  = `{"type":"m.ignored_user_list","content":{"ignored_users":{"@bob:example.org":{}}}}`
	ignoreNone = `{"type":"m.ignored_user_list","content":{"ignored_users":{}}}`
)

func TestIgnoredUserIsHidden(t *testing.T) {
	c := testClient(t)
	c.applyAccountData(events(t, testRules))
	c.synced = true
	add := func(raw ...string) { c.applyRoom(roomID, roomUpdate{Timeline: events(t, raw...)}) }
	add(textEvent("$root", "carol", 1000, "plan", ""),
		textEvent("$t1", "carol", 1100, "one", inThread("$root")),
		textEvent("$t2", "bob", 1200, "two", inThread("$root")),
		`{"type":"m.reaction","event_id":"$r1","sender":"@bob:example.org","origin_server_ts":1300,"content":{"m.relates_to":{"rel_type":"m.annotation","event_id":"$root","key":"+1"}}}`,
		`{"type":"m.room.member","event_id":"$j","sender":"@bob:example.org","state_key":"@bob:example.org","origin_server_ts":1400,"content":{"membership":"join","displayname":"Bob"}}`,
		textEvent("$b", "bob", 1500, "spam", ""),
		textEvent("$c", "carol", 1600, "hello", ""))
	add(textEvent("$t3", "bob", 1700, "three", inThread("$root"))) // News: counted on the root
	r := c.rooms[roomID]
	r.typing = []id.UserID{"@bob:example.org", "@carol:example.org"}
	r.Receipts = map[id.UserID]string{"@bob:example.org": "$c", "@dan:example.org": "$c"}

	c.changed = map[string]bool{}
	c.applyAccountData(events(t, ignoreBob))
	if !c.changed[roomID.String()] {
		t.Error("the room does not show the new list")
	}
	c.notices = nil
	add(textEvent("$b2", "bob", 1800, "me!", mentionMe))
	if len(c.notices) != 0 {
		t.Errorf("notices: %+v", c.notices)
	}

	msgs := c.Timeline(roomID.String())
	if got := timelineIDs(msgs); got != "$root $j $c" {
		t.Fatalf("timeline %q", got)
	}
	if root := msgs[0]; root.ThreadCount != 1 || root.ThreadLast == nil || root.ThreadLast.ID != "$t1" || len(root.Reactions) != 0 {
		t.Errorf("root: %+v", root)
	}
	if got := msgs[2].SeenBy; !slices.Equal(got, []string{"dan"}) {
		t.Errorf("seen by %v", got)
	}
	if got := timelineIDs(c.Thread(roomID.String(), "$root")); got != "$root $t1" {
		t.Errorf("thread %q", got)
	}
	if got := c.snapshot()[0].Typing; !slices.Equal(got, []string{"carol"}) {
		t.Errorf("typing %v", got)
	}
	if _, err := c.FetchMessage(context.Background(), roomID.String(), "$b"); err == nil {
		t.Error("a jump finds the hidden message")
	}

	// An invite from them neither shows nor notifies
	invite := roomUpdate{state: events(t, `{"type":"m.room.member","state_key":"@me:example.org","sender":"@bob:example.org","content":{"membership":"invite"}}`)}
	c.applyRoom("!inv:example.org", invite)
	if n := len(c.snapshot()); n != 1 || len(c.notices) != 0 {
		t.Errorf("%d rooms, notices %+v", n, c.notices)
	}

	// The history loads anew, with what the server left out meanwhile
	r.PrevBatch = "old"
	r.Timeline = append(r.Timeline, Message{ID: "txn", Sender: "@me:example.org", Pending: true})
	c.applyAccountData(events(t, ignoreNone))
	if got := timelineIDs(c.Timeline(roomID.String())); got != "txn" || r.PrevBatch != "" || !c.gaps[roomID.String()] || len(c.snapshot()) != 2 {
		t.Errorf("after un-ignoring: %q, from %q, gaps %v", got, r.PrevBatch, c.gaps)
	}
}

func TestIgnoredThreadDisappears(t *testing.T) {
	c := testClient(t)
	c.applyAccountData(events(t, ignoreBob))
	root := strings.TrimSuffix(textEvent("$root", "carol", 1000, "plan", ""), "}") +
		`,"unsigned":{"m.relations":{"m.thread":{"count":1,"latest_event":` + textEvent("$t", "bob", 3000, "spam", inThread("$root")) + `}}}}`
	c.applyRoom(roomID, roomUpdate{Timeline: events(t, root, textEvent("$t", "bob", 3000, "spam", inThread("$root")))})
	if m := c.Timeline(roomID.String())[0]; m.ThreadCount != 0 || m.ThreadLast != nil {
		t.Errorf("summary of a thread with only ignored replies: %+v", m)
	}
}

func TestSetIgnored(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	stored := "" // Account data on the server
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case !strings.HasSuffix(r.URL.Path, "/account_data/"+event.AccountDataIgnoredUserList.Type):
			http.NotFound(w, r)
		case r.Method == http.MethodPut:
			data, _ := io.ReadAll(r.Body)
			stored = string(data)
			_, _ = io.WriteString(w, "{}")
		case stored == "":
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"errcode":"M_NOT_FOUND","error":"none"}`)
		default:
			_, _ = io.WriteString(w, stored)
		}
	}))
	defer srv.Close()
	acc := config.Account{Homeserver: srv.URL, UserID: "@me:example.org", DeviceID: "DEV", AccessToken: "x"}
	c, err := New(acc, func(any) {})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, bad := range []string{"@me:example.org", "bob", "@bob:example.org please"} {
		if c.SetIgnored(ctx, bad, true) == nil || stored != "" {
			t.Errorf("accepted %q", bad)
		}
	}
	if err := c.SetIgnored(ctx, "@bob:example.org", true); err != nil {
		t.Fatal(err)
	}
	// Another client adds one, with a field we do not know
	stored = `{"ignored_users":{"@bob:example.org":{},"@eve:example.org":{"x":1}}}`
	if err := c.SetIgnored(ctx, "@bob:example.org", false); err != nil {
		t.Fatal(err)
	}
	var list ignoredList
	if err := json.Unmarshal([]byte(stored), &list); err != nil || len(list.Users) != 1 || string(list.Users["@eve:example.org"]) != `{"x":1}` {
		t.Errorf("stored %s, %v", stored, err)
	}

	// The list survives a restart: sync only sends it again when it changes
	if err := c.saveState(); err != nil {
		t.Fatal(err)
	}
	c2, _ := New(acc, func(any) {})
	c2.loadState()
	if got := c2.Ignored(); !slices.Equal(got, []string{"@eve:example.org"}) {
		t.Errorf("restored %v", got)
	}
}
