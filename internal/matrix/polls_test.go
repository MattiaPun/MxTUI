package matrix

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/MattiaPun/MxTUI/internal/config"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/crypto/olm"
	"maunium.net/go/mautrix/event"
)

func pollEvent(id, sender string, ts int, kind string, maxPicks int, extra string) string {
	return fmt.Sprintf(`{"type":"org.matrix.msc3381.poll.start","event_id":%q,"sender":"@%s:example.org","origin_server_ts":%d,"content":{"org.matrix.msc3381.poll.start":%s%s}}`,
		id, sender, ts, pollStart("Lunch?", kind, maxPicks), extra)
}

func pollStart(question, kind string, maxPicks int) string {
	return fmt.Sprintf(`{"kind":"org.matrix.msc3381.poll.%s","max_selections":%d,"question":{"org.matrix.msc1767.text":%q},"answers":[{"id":"a","org.matrix.msc1767.text":"Pizza"},{"id":"b","org.matrix.msc1767.text":"Soup"},{"id":"a","org.matrix.msc1767.text":"twice"}]}`,
		kind, maxPicks, question)
}

func voteEvent(id, sender string, ts int, answers string) string {
	return fmt.Sprintf(`{"type":"org.matrix.msc3381.poll.response","event_id":%q,"sender":"@%s:example.org","origin_server_ts":%d,"content":{"m.relates_to":{"rel_type":"m.reference","event_id":"$p"},"org.matrix.msc3381.poll.response":{"answers":%s}}}`,
		id, sender, ts, answers)
}

func endEvent(id, sender string, ts int) string {
	return fmt.Sprintf(`{"type":"org.matrix.msc3381.poll.end","event_id":%q,"sender":"@%s:example.org","origin_server_ts":%d,"content":{"m.relates_to":{"rel_type":"m.reference","event_id":"$p"},"org.matrix.msc3381.poll.end":{}}}`, id, sender, ts)
}

// tally is the first message as "a/b votes of voters".
func tally(c *Client) string {
	p := c.Timeline(roomID.String())[0].Poll
	if p == nil {
		return "no poll"
	}
	votes, voters := p.Tally()
	return fmt.Sprintf("%d/%d of %d", votes["a"], votes["b"], voters)
}

func TestPoll(t *testing.T) {
	batch := []string{
		pollEvent("$p", "bob", 1000, "disclosed", 1, ""),
		voteEvent("$v1", "bob", 2000, `["a"]`),
		voteEvent("$v2", "carol", 2100, `["a"]`),
		voteEvent("$v3", "bob", 3000, `["b","a"]`), // Changed his mind, and one answer too many
		voteEvent("$v4", "dave", 3100, `["a","nope"]`),
		voteEvent("$v5", "erin", 3200, `[]`),
		endEvent("$e0", "carol", 3300), // Not hers to end
		endEvent("$e1", "bob", 4000),
		voteEvent("$v6", "carol", 5000, `["b"]`), // Too late
		endEvent("$e2", "bob", 6000),
	}
	backwards := slices.Clone(batch)
	slices.Reverse(backwards)
	for name, raw := range map[string][]string{"in order": batch, "backwards": backwards, "twice": append(slices.Clone(batch), batch...)} {
		c := testClient(t)
		for _, evt := range raw { // One by one: older relations wait for the poll
			c.applyRoom(roomID, roomUpdate{Timeline: events(t, evt)})
		}
		msgs := c.Timeline(roomID.String())
		if len(msgs) != 1 || msgs[0].Kind != KindPoll || msgs[0].Body != "[poll] Lunch?\n1. Pizza\n2. Soup" {
			t.Fatalf("%s: %+v", name, msgs)
		}
		if p := msgs[0].Poll; !p.Ended || p.EndedAt.UnixMilli() != 4000 || !p.Disclosed || tally(c) != "1/1 of 2" {
			t.Errorf("%s: %s, %+v", name, tally(c), p)
		}
	}
}

func TestPollChanges(t *testing.T) {
	c := testClient(t)
	c.synced = true
	apply := func(raw ...string) { c.applyRoom(roomID, roomUpdate{Timeline: events(t, raw...)}) }
	apply(pollEvent("$p", "bob", 1000, "undisclosed", 9, ""), voteEvent("$v1", "carol", 2000, `["b","b","a"]`))
	p := c.Timeline(roomID.String())[0].Poll
	if tally(c) != "1/1 of 1" || p.Max != 2 || p.ShowsVotes() || !slices.Equal(p.Picks("@carol:example.org"), []string{"b", "a"}) {
		t.Errorf("several answers: %s %+v", tally(c), p)
	}

	// The copy of the UI does not change with the next vote
	apply(voteEvent("$v2", "dave", 2500, `["a"]`))
	if _, voters := p.Tally(); voters != 1 {
		t.Error("the votes of the copy changed")
	}
	apply(`{"type":"m.room.redaction","event_id":"$r","sender":"@dave:example.org","origin_server_ts":2600,"redacts":"$v2","content":{}}`)
	if tally(c) != "1/1 of 1" {
		t.Errorf("a deleted vote counts: %s", tally(c))
	}

	edit := func(sender string) string {
		return strings.TrimSuffix(pollEvent("$ed"+sender, sender, 2700, "disclosed", 1, `,"m.relates_to":{"rel_type":"m.replace","event_id":"$p"}`), "}}") +
			`,"m.new_content":{"org.matrix.msc3381.poll.start":` + pollStart("Dinner?", "disclosed", 1) + `}}}`
	}
	apply(edit("carol"))
	if msgs := c.Timeline(roomID.String()); len(msgs) != 1 || msgs[0].Edited {
		t.Errorf("edit by somebody else: %+v", msgs)
	}
	apply(edit("bob"))
	if m := c.Timeline(roomID.String())[0]; !m.Edited || m.Poll.Question != "Dinner?" || tally(c) != "0/1 of 1" {
		t.Errorf("edit: %+v %s", m.Poll, tally(c))
	}

	// Survives the state file, with its votes
	data, err := json.Marshal(c.rooms[roomID])
	if err != nil {
		t.Fatal(err)
	}
	c.rooms[roomID] = &roomData{}
	if err := json.Unmarshal(data, c.rooms[roomID]); err != nil || tally(c) != "0/1 of 1" {
		t.Errorf("saved: %v %s", err, tally(c))
	}

	hits := func() int {
		found, _ := c.SearchMessages(canceled(), "soup")
		return len(found)
	}
	c.rooms[roomID].Encrypted = true
	if hits() != 1 {
		t.Error("search misses the poll")
	}
	apply(`{"type":"m.room.redaction","event_id":"$r2","sender":"@bob:example.org","origin_server_ts":2800,"redacts":"$p","content":{}}`,
		voteEvent("$v3", "erin", 2900, `["a"]`))
	if m := c.Timeline(roomID.String())[0]; m.Kind != KindRedacted || m.Poll != nil || hits() != 0 {
		t.Errorf("deleted: %+v", m)
	}
}

// canceled keeps a test off the network.
func canceled() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func TestPollEndByModerator(t *testing.T) {
	c := testClient(t)
	c.applyRoom(roomID, roomUpdate{
		state:    events(t, `{"type":"m.room.power_levels","state_key":"","content":{"users":{"@mod:example.org":50}}}`),
		Timeline: events(t, pollEvent("$p", "bob", 1000, "undisclosed", 1, ""), endEvent("$e", "mod", 2000)),
	})
	if p := c.Timeline(roomID.String())[0].Poll; !p.Ended || !p.ShowsVotes() {
		t.Errorf("%+v", p)
	}
}

func TestPollNotice(t *testing.T) {
	c := testClient(t)
	c.synced = true
	c.applyAccountData(events(t, strings.Replace(testRules, `"pattern":"m.room.message"`, `"pattern":"org.matrix.msc3381.poll.start"`, 1)))
	c.applyRoom(roomID, roomUpdate{Timeline: events(t, textEvent("$0", "bob", 1000, "old", ""))})
	c.applyRoom(roomID, roomUpdate{Timeline: events(t, pollEvent("$p", "bob", 2000, "disclosed", 1, ""), voteEvent("$v", "bob", 3000, `["a"]`))})
	if len(c.notices) != 1 || !strings.Contains(c.notices[0].Msg.Body, "Lunch?") {
		t.Errorf("%+v", c.notices)
	}
}

// The votes and the end wait until the poll can be read.
func TestEncryptedPoll(t *testing.T) {
	c := testClient(t)
	withMachine(t, c)
	sess, err := olm.NewOutboundGroupSession()
	if err != nil {
		t.Fatal(err)
	}
	key := sess.Key()
	var batch []*event.Event
	for _, raw := range []string{pollEvent("$p", "bob", 1000, "undisclosed", 1, ""), voteEvent("$v", "bob", 2000, `["b"]`), endEvent("$e", "bob", 3000)} {
		batch = append(batch, megolmEvent(t, sess, raw))
	}
	c.mu.Lock()
	c.applyRoom(roomID, roomUpdate{Timeline: batch})
	c.mu.Unlock()
	igs, err := crypto.NewInboundGroupSession("sender", "signing", roomID, key, 0, 0, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.mach.StoreGroupSession(context.Background(), igs); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		msgs := c.Timeline(roomID.String())
		return len(msgs) == 1 && msgs[0].Poll != nil && msgs[0].Poll.Ended && tally(c) == "0/1 of 1"
	})
}

// megolmEvent encrypts a raw event the way clients do: the relation stays
// readable, outside the encrypted part only.
func megolmEvent(t *testing.T, sess olm.OutboundGroupSession, raw string) *event.Event {
	t.Helper()
	var evt map[string]any
	if err := json.Unmarshal([]byte(raw), &evt); err != nil {
		t.Fatal(err)
	}
	content := evt["content"].(map[string]any)
	relation := content["m.relates_to"]
	delete(content, "m.relates_to")
	plain, err := json.Marshal(map[string]any{"type": evt["type"], "room_id": roomID, "content": content})
	if err != nil {
		t.Fatal(err)
	}
	ciphertext, err := sess.Encrypt(plain)
	if err != nil {
		t.Fatal(err)
	}
	evt["type"] = "m.room.encrypted"
	evt["content"] = map[string]any{"algorithm": "m.megolm.v1.aes-sha2", "sender_key": "sender", "session_id": sess.ID(), "ciphertext": string(ciphertext)}
	if relation != nil {
		evt["content"].(map[string]any)["m.relates_to"] = relation
	}
	data, err := json.Marshal(evt)
	if err != nil {
		t.Fatal(err)
	}
	return events(t, string(data))[0]
}

func TestVote(t *testing.T) {
	var path, body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		path, body = r.URL.Path, string(data)
		_, _ = w.Write([]byte(`{"event_id":"$v"}`))
	}))
	defer srv.Close()
	c, err := New(config.Account{Homeserver: srv.URL, UserID: "@me:example.org", AccessToken: "x"}, func(any) {})
	if err != nil {
		t.Fatal(err)
	}
	c.applyRoom(roomID, roomUpdate{Timeline: events(t, pollEvent("$p", "bob", 1000, "disclosed", 1, ""))})
	for _, answers := range [][]string{{"b"}, nil} {
		if err := c.Vote(context.Background(), roomID.String(), "$p", answers); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(path, "/send/org.matrix.msc3381.poll.response/") {
			t.Errorf("path %s", path)
		}
		sent := events(t, fmt.Sprintf(`{"type":"org.matrix.msc3381.poll.response","event_id":"$v","sender":"@me:example.org","origin_server_ts":2000,"content":%s}`, body))
		c.applyRoom(roomID, roomUpdate{Timeline: sent})
		if got := c.Timeline(roomID.String())[0].Poll.Picks("@me:example.org"); !slices.Equal(got, answers) || strings.Contains(body, "null") {
			t.Errorf("voted %v, got %v from %s", answers, got, body)
		}
	}

	// Never in clear text into an encrypted room
	path = ""
	c.rooms[roomID].Encrypted = true
	if err := c.Vote(context.Background(), roomID.String(), "$p", []string{"a"}); err == nil || path != "" {
		t.Errorf("sent to %q, %v", path, err)
	}
}

func TestCreateAndEndPoll(t *testing.T) {
	var path, body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		path, body = r.URL.Path, string(data)
		_, _ = w.Write([]byte(`{"event_id":"$p"}`))
	}))
	defer srv.Close()
	c, err := New(config.Account{Homeserver: srv.URL, UserID: "@me:example.org", AccessToken: "x"}, func(any) {})
	if err != nil {
		t.Fatal(err)
	}
	c.applyRoom(roomID, roomUpdate{Timeline: events(t, pollEvent("$old", "bob", 500, "disclosed", 1, ""))})
	draft := Draft{Poll: []string{"Lunch?", "Pizza", "Soup"}, Thread: "$old"}
	if err := c.Send(context.Background(), roomID.String(), draft); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"org.matrix.msc1767.text":"Lunch?\n1. Pizza\n2. Soup"`, `"kind":"org.matrix.msc3381.poll.disclosed"`, `"max_selections":1`, `"rel_type":"m.thread"`, `"m.mentions":{}`} {
		if !strings.Contains(body, want) {
			t.Errorf("no %s in %s", want, body)
		}
	}
	if !strings.Contains(path, "/send/org.matrix.msc3381.poll.start/") {
		t.Errorf("path %s", path)
	}
	echo := c.rooms[roomID].find("$p")
	if echo == nil || echo.Kind != KindPoll || echo.Pending || echo.ThreadRoot != "$old" || len(echo.Poll.Answers) != 2 || echo.Poll.Max != 1 || !echo.Poll.Disclosed {
		t.Fatalf("echo %+v", echo)
	}

	if err := c.EndPoll(context.Background(), roomID.String(), "$p"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(path, "/send/org.matrix.msc3381.poll.end/") || !strings.Contains(body, `"org.matrix.msc1767.text":`) {
		t.Errorf("end: %s %s", path, body)
	}
	c.applyRoom(roomID, roomUpdate{Timeline: events(t, fmt.Sprintf(`{"type":"org.matrix.msc3381.poll.end","event_id":"$e","sender":"@me:example.org","origin_server_ts":%d,"content":%s}`, echo.Time.UnixMilli()+1, body))})
	if !c.rooms[roomID].find("$p").Poll.Ended {
		t.Error("our end event does not end the poll")
	}

	// Never in clear text into an encrypted room
	path = ""
	c.rooms[roomID].Encrypted = true
	if c.Send(context.Background(), roomID.String(), draft) == nil || c.EndPoll(context.Background(), roomID.String(), "$p") == nil || path != "" {
		t.Errorf("sent to %q", path)
	}
}

func TestIgnoredVotesDoNotCount(t *testing.T) {
	c := testClient(t)
	c.applyRoom(roomID, roomUpdate{Timeline: events(t, pollEvent("$p", "carol", 1000, "disclosed", 1, ""),
		voteEvent("$v1", "bob", 2000, `["a"]`), voteEvent("$v2", "carol", 2000, `["b"]`))})
	c.applyAccountData(events(t, ignoreBob))
	if got := tally(c); got != "0/1 of 1" {
		t.Errorf("ignored: %s", got)
	}
}
