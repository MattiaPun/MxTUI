package matrix

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"git.punjwani.pm/Mattia/MxTUI/internal/config"
	"maunium.net/go/mautrix/event"
)

func textEvent(id, sender string, ts int, body, extra string) string {
	return fmt.Sprintf(`{"type":"m.room.message","event_id":%q,"sender":"@%s:example.org","origin_server_ts":%d,"content":{"msgtype":"m.text","body":%q%s}}`, id, sender, ts, body, extra)
}

func inThread(root string) string {
	return fmt.Sprintf(`,"m.relates_to":{"rel_type":"m.thread","event_id":%q,"is_falling_back":true,"m.in_reply_to":{"event_id":%q}}`, root, root)
}

func timelineIDs(msgs []Message) string {
	var out []string
	for _, m := range msgs {
		out = append(out, m.ID)
	}
	return strings.Join(out, " ")
}

func TestThreadSummary(t *testing.T) {
	c := testClient(t)
	add := func(raw ...string) { c.applyRoom(roomID, roomUpdate{Timeline: events(t, raw...)}) }
	add(textEvent("$root", "bob", 1000, "plan", ""))
	add(textEvent("$t1", "bob", 2000, "one", inThread("$root")))
	add(textEvent("$m", "bob", 3000, "main", ""))
	add(textEvent("$t2", "bob", 4000, "two", inThread("$root")))

	msgs := c.Timeline(roomID.String())
	if got := timelineIDs(msgs); got != "$root $m $t2" {
		t.Fatalf("timeline %q", got)
	}
	if root := msgs[0]; root.ThreadCount != 2 || root.ThreadLast == nil || root.ThreadLast.Body != "two" {
		t.Errorf("summary: %+v", root)
	}
	if !msgs[2].ThreadNote || msgs[2].ReplyTo != "" {
		t.Errorf("note: %+v", msgs[2])
	}
	if got := timelineIDs(c.Thread(roomID.String(), "$root")); got != "$root $t1 $t2" {
		t.Errorf("thread %q", got)
	}

	add(textEvent("$t2", "bob", 4000, "two", inThread("$root"))) // Again
	if n := c.rooms[roomID].find("$root").ThreadCount; n != 2 {
		t.Errorf("count %d after a duplicate", n)
	}
	add(`{"type":"m.room.redaction","event_id":"$x","sender":"@bob:example.org","origin_server_ts":5000,"redacts":"$t2","content":{}}`)
	msgs = c.Timeline(roomID.String())
	if msgs[0].ThreadCount != 1 || msgs[0].ThreadLast.Body != "one" || timelineIDs(msgs) != "$root $m" {
		t.Errorf("after redaction: %q %+v", timelineIDs(msgs), msgs[0])
	}
}

func TestBundledThread(t *testing.T) {
	c := testClient(t)
	root := strings.TrimSuffix(textEvent("$root", "bob", 1000, "plan", ""), "}") +
		`,"unsigned":{"m.relations":{"m.thread":{"count":7,"current_user_participated":false,"latest_event":` + textEvent("$t7", "bob", 3000, "seven", inThread("$root")) + `}}}}`
	c.applyRoom(roomID, roomUpdate{Timeline: events(t, root)})
	m := c.Timeline(roomID.String())[0]
	if m.ThreadCount != 7 || m.ThreadLast == nil || m.ThreadLast.Body != "seven" {
		t.Fatalf("bundle: %+v", m)
	}
	c.applyRoom(roomID, roomUpdate{Timeline: events(t, textEvent("$t7", "bob", 3000, "seven", inThread("$root")))})
	if n := c.Timeline(roomID.String())[0].ThreadCount; n != 7 {
		t.Errorf("count %d: the bundle had this reply already", n)
	}
	c.applyRoom(roomID, roomUpdate{Timeline: events(t, textEvent("$t8", "bob", 4000, "eight", inThread("$root")))})
	if n := c.Timeline(roomID.String())[0].ThreadCount; n != 8 {
		t.Errorf("count %d after a new reply", n)
	}
}

func TestThreadEcho(t *testing.T) {
	c := testClient(t)
	c.applyRoom(roomID, roomUpdate{Timeline: events(t, textEvent("$root", "bob", 1000, "plan", ""))})
	c.echo(roomID, Message{ID: "txn", Sender: "@me:example.org", ThreadRoot: "$root", Pending: true, Body: "hi", Time: Message{}.Time.AddDate(9000, 0, 0)})
	c.confirmEcho(roomID, "txn", "$t1")
	c.applyRoom(roomID, roomUpdate{Timeline: events(t,
		textEvent("$t1", "me", 2000, "hi", inThread("$root")),
		textEvent("$t2", "bob", 3000, "yo", inThread("$root")))})
	if got := timelineIDs(c.Thread(roomID.String(), "$root")); got != "$root $t1 $t2" {
		t.Errorf("thread %q: the echo kept the time of our clock", got)
	}
	if n := c.rooms[roomID].find("$root").ThreadCount; n != 2 {
		t.Errorf("count %d", n)
	}
}

func TestLoadThread(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/relations/") && r.URL.Query().Get("from") == "":
			_, _ = fmt.Fprintf(w, `{"next_batch":"p2","chunk":[%s,%s]}`,
				`{"type":"m.reaction","event_id":"$re","sender":"@bob:example.org","origin_server_ts":2500,"content":{"m.relates_to":{"rel_type":"m.annotation","event_id":"$t1","key":"+1"}}}`,
				textEvent("$t2", "bob", 2200, "two", inThread("$root")))
		case strings.Contains(r.URL.Path, "/relations/"):
			_, _ = fmt.Fprintf(w, `{"chunk":[%s]}`, textEvent("$t1", "bob", 2000, "one", inThread("$root")))
		case strings.Contains(r.URL.Path, "/event/"):
			_, _ = fmt.Fprint(w, textEvent("$root", "bob", 1000, "plan", ""))
		case strings.HasSuffix(r.URL.Path, "/messages"):
			_, _ = fmt.Fprintf(w, `{"chunk":[%s,%s,%s],"end":"older"}`, textEvent("$t2", "bob", 2200, "two", inThread("$root")),
				textEvent("$t1", "bob", 2000, "one", inThread("$root")), textEvent("$root", "bob", 1000, "plan", ""))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c, err := New(config.Account{Homeserver: srv.URL, UserID: "@me:example.org", AccessToken: "x"}, func(any) {})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	c.applyRoom(roomID, roomUpdate{Timeline: events(t, textEvent("$t3", "bob", 3000, "three", inThread("$root")))})
	check := func(when string) {
		t.Helper()
		msgs := c.Thread(roomID.String(), "$root")
		if got := timelineIDs(msgs); got != "$root $t1 $t2 $t3" {
			t.Fatalf("%s: thread %q", when, got)
		}
		if len(msgs[1].Reactions) != 1 {
			t.Errorf("%s: reaction lost", when)
		}
		if n := c.rooms[roomID].find("$root").ThreadCount; n != 3 {
			t.Errorf("%s: count %d", when, n)
		}
	}
	for range 2 { // Loading again adds nothing
		if err := c.LoadThread(ctx, roomID.String(), "$root"); err != nil {
			t.Fatal(err)
		}
		check("loaded")
	}
	if got := timelineIDs(c.Timeline(roomID.String())); got != "$t3" {
		t.Errorf("timeline %q: older thread messages leaked in", got)
	}
	// Paging back takes the messages over, with their reactions
	if _, err := c.Paginate(ctx, roomID.String()); err != nil {
		t.Fatal(err)
	}
	check("paged")
	if n := len(c.rooms[roomID].Timeline); n != 4 || len(c.rooms[roomID].threads["$root"]) != 0 {
		t.Errorf("%d in the timeline", n)
	}
	// A sync gap drops the buffer; the UI hears of it and loads the thread again
	if len(c.gaps) != 0 {
		t.Error("a gap without a limited sync")
	}
	c.applyRoom(roomID, roomUpdate{Timeline: events(t, textEvent("$t3", "bob", 3000, "three", inThread("$root")))})
	c.applyRoom(roomID, roomUpdate{limited: true, Timeline: events(t, textEvent("$t9", "bob", 9000, "nine", inThread("$root")))})
	if !c.gaps[roomID.String()] {
		t.Error("the gap was not reported")
	}
	if err := c.LoadThread(ctx, roomID.String(), "$root"); err != nil {
		t.Fatal(err)
	}
	if got := timelineIDs(c.Thread(roomID.String(), "$root")); got != "$root $t1 $t2 $t9" { // This server never had $t3
		t.Errorf("after a gap: thread %q", got)
	}
	if err := c.LoadThread(ctx, "!gone:example.org", "$root"); err != nil {
		t.Errorf("room left meanwhile: %v", err)
	}
}

func TestReplyInThread(t *testing.T) {
	c := testClient(t)
	c.applyRoom(roomID, roomUpdate{Timeline: events(t,
		textEvent("$root", "bob", 1000, "plan", ""), textEvent("$t1", "bob", 2000, "one", inThread("$root")))})
	var content event.MessageEventContent
	c.relate(roomID, &content, Draft{Thread: "$root"})
	if rel := content.RelatesTo; rel.GetThreadParent() != "$root" || rel.InReplyTo.EventID != "$t1" || rel.GetNonFallbackReplyTo() != "" {
		t.Errorf("plain: %+v", rel)
	}
	c.relate(roomID, &content, Draft{Thread: "$root", ReplyTo: "$root"})
	if rel := content.RelatesTo; rel.GetThreadParent() != "$root" || rel.GetNonFallbackReplyTo() != "$root" {
		t.Errorf("reply: %+v", rel)
	}
}

func TestFetchMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/event/$old") {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprint(w, strings.TrimSuffix(textEvent("$old", "bob", 1000, "first", inThread("$root")), "}")+
			`,"unsigned":{"m.relations":{"m.replace":{"type":"m.room.message","event_id":"$e","sender":"@bob:example.org","origin_server_ts":2000,"content":{"msgtype":"m.text","body":"* fixed","m.new_content":{"msgtype":"m.text","body":"fixed"},"m.relates_to":{"rel_type":"m.replace","event_id":"$old"}}}}}}`)
	}))
	defer srv.Close()
	c, err := New(config.Account{Homeserver: srv.URL, UserID: "@me:example.org", AccessToken: "x"}, func(any) {})
	if err != nil {
		t.Fatal(err)
	}
	c.applyRoom(roomID, roomUpdate{Timeline: events(t, textEvent("$new", "bob", 3000, "new", ""))})
	ctx := context.Background()
	if msg, err := c.FetchMessage(ctx, roomID.String(), "$new"); err != nil || msg.Body != "new" {
		t.Errorf("loaded: %+v %v", msg, err)
	}
	if msg, err := c.FetchMessage(ctx, roomID.String(), "$old"); err != nil || msg.Body != "fixed" || !msg.Edited || msg.ThreadRoot != "$root" {
		t.Errorf("from the server: %+v %v", msg, err)
	}
	if got := timelineIDs(c.Timeline(roomID.String())); got != "$new" {
		t.Errorf("timeline %q: the message leaked in", got)
	}
	if _, err := c.FetchMessage(ctx, roomID.String(), "$none"); err == nil {
		t.Error("no error for an unknown message")
	}
	if _, err := c.FetchMessage(ctx, "!gone:example.org", "$new"); err == nil {
		t.Error("no error for an unknown room")
	}
}
