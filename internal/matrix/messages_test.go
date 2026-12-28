package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/MattiaPun/MxTUI/internal/config"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto/cryptohelper"
	"maunium.net/go/mautrix/event"
)

func TestReactionsAggregateAndRedact(t *testing.T) {
	c := testClient(t)
	// The reaction arrives before its target (newer page first): it waits
	c.applyRoom(roomID, roomUpdate{Timeline: events(t,
		`{"type":"m.reaction","event_id":"$r0","sender":"@carol:example.org","origin_server_ts":500,"content":{"m.relates_to":{"rel_type":"m.annotation","event_id":"$1","key":"🎉"}}}`)})
	c.applyRoom(roomID, roomUpdate{Timeline: events(t,
		`{"type":"m.room.message","event_id":"$1","sender":"@bob:example.org","origin_server_ts":1000,"content":{"msgtype":"m.text","body":"hello"}}`,
		`{"type":"m.reaction","event_id":"$r1","sender":"@bob:example.org","origin_server_ts":2000,"content":{"m.relates_to":{"rel_type":"m.annotation","event_id":"$1","key":"+1"}}}`,
		`{"type":"m.reaction","event_id":"$r2","sender":"@me:example.org","origin_server_ts":3000,"content":{"m.relates_to":{"rel_type":"m.annotation","event_id":"$1","key":"+1"}}}`,
		`{"type":"m.reaction","event_id":"$r2","sender":"@me:example.org","origin_server_ts":3000,"content":{"m.relates_to":{"rel_type":"m.annotation","event_id":"$1","key":"+1"}}}`,
	)})

	got := c.Timeline(roomID.String())
	if len(got) != 1 || len(got[0].Reactions) != 2 {
		t.Fatalf("reactions: %+v", got)
	}
	if re := got[0].Reactions[0]; re.Key != "🎉" || len(re.Events) != 1 {
		t.Errorf("pending reaction not applied: %+v", re)
	}
	if re := got[0].Reactions[1]; re.Key != "+1" || len(re.Events) != 2 {
		t.Errorf("duplicate event counted twice: %+v", re)
	}

	c.applyRoom(roomID, roomUpdate{Timeline: events(t,
		`{"type":"m.room.redaction","event_id":"$x","sender":"@carol:example.org","origin_server_ts":4000,"redacts":"$r0","content":{}}`)})
	got = c.Timeline(roomID.String())
	if len(got[0].Reactions) != 1 || got[0].Reactions[0].Key != "+1" {
		t.Errorf("redacted reaction still shown: %+v", got[0].Reactions)
	}
}

func TestReplyAndPills(t *testing.T) {
	c := testClient(t)
	c.applyRoom(roomID, roomUpdate{Timeline: events(t,
		`{"type":"m.room.message","event_id":"$2","sender":"@bob:example.org","origin_server_ts":1000,"content":{"msgtype":"m.text","body":"Me: hi","format":"org.matrix.custom.html","formatted_body":"<a href=\"https://matrix.to/#/@me:example.org\">Me</a>: hi","m.relates_to":{"m.in_reply_to":{"event_id":"$1"}}}}`)})
	got := c.Timeline(roomID.String())
	if got[0].ReplyTo != "$1" || len(got[0].Pills) != 1 || got[0].Pills[0] != "Me" {
		t.Errorf("reply or pill missing: %+v", got[0])
	}
}

func TestEphemeral(t *testing.T) {
	c := testClient(t)
	c.applyRoom(roomID, roomUpdate{Timeline: events(t,
		`{"type":"m.room.message","event_id":"$1","sender":"@me:example.org","origin_server_ts":1000,"content":{"msgtype":"m.text","body":"hello"}}`)})
	for _, evt := range events(t,
		`{"type":"m.receipt","content":{"$1":{"m.read":{"@bob:example.org":{"ts":1},"@me:example.org":{"ts":1}}},"$0":{"m.read":{"@carol:example.org":{"ts":1}}}}}`,
		`{"type":"m.typing","content":{"user_ids":["@bob:example.org","@me:example.org"]}}`,
	) {
		c.applyEphemeral(roomID, evt)
	}
	got := c.Timeline(roomID.String())
	if strings.Join(got[0].SeenBy, ",") != "bob" {
		t.Errorf("seen by: %v", got[0].SeenBy)
	}
	if rooms := c.snapshot(); strings.Join(rooms[0].Typing, ",") != "bob" {
		t.Errorf("typing: %v", rooms[0].Typing)
	}
}

func TestEchoConfirm(t *testing.T) {
	c := testClient(t)
	// Send returned first: the echo takes the event ID, sync dedupes
	c.echo(roomID, Message{ID: "txn1", Pending: true})
	c.confirmEcho(roomID, "txn1", "$1")
	c.applyRoom(roomID, roomUpdate{Timeline: events(t,
		`{"type":"m.room.message","event_id":"$1","sender":"@me:example.org","origin_server_ts":1000,"content":{"msgtype":"m.text","body":"a"}}`)})
	// Sync was first: the echo goes away
	c.echo(roomID, Message{ID: "txn2", Pending: true})
	c.applyRoom(roomID, roomUpdate{Timeline: events(t,
		`{"type":"m.room.message","event_id":"$2","sender":"@me:example.org","origin_server_ts":2000,"content":{"msgtype":"m.text","body":"b"}}`)})
	c.confirmEcho(roomID, "txn2", "$2")
	// Failed send: the echo goes away
	c.echo(roomID, Message{ID: "txn3", Pending: true})
	c.confirmEcho(roomID, "txn3", "")

	got := c.Timeline(roomID.String())
	if len(got) != 2 || got[0].ID != "$1" || got[0].Pending || got[1].ID != "$2" {
		t.Errorf("timeline: %+v", got)
	}
}

func TestRenderDraft(t *testing.T) {
	if err := config.LoadConfig(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	c := testClient(t)
	c.applyRoom(roomID, roomUpdate{state: events(t,
		`{"type":"m.room.member","state_key":"@bob:example.org","content":{"membership":"join","displayname":"Bob"}}`)})

	plain := c.renderDraft(roomID, Draft{Text: "just text"})
	if plain.FormattedBody != "" || plain.Body != "just text" {
		t.Errorf("plain text got HTML: %+v", plain)
	}

	md := c.renderDraft(roomID, Draft{Text: "hi @bob:example.org, **bold**"})
	if !strings.Contains(md.FormattedBody, `<a href="https://matrix.to/#/@bob:example.org">Bob</a>`) || !strings.Contains(md.FormattedBody, "<strong>bold</strong>") {
		t.Errorf("formatted: %q", md.FormattedBody)
	}
	if md.Mentions == nil || len(md.Mentions.UserIDs) != 1 || md.Mentions.UserIDs[0] != "@bob:example.org" {
		t.Errorf("mentions: %+v", md.Mentions)
	}

	raw := c.renderDraft(roomID, Draft{Text: "**not bold**", Format: FormatPlain})
	if raw.FormattedBody != "" || raw.Body != "**not bold**" {
		t.Errorf("/plain: %+v", raw)
	}
	html := c.renderDraft(roomID, Draft{Text: "<b>x</b>", Format: FormatHTML})
	if html.Format != event.FormatHTML || html.FormattedBody != "<b>x</b>" {
		t.Errorf("/html: %+v", html)
	}
	spoiler := c.renderDraft(roomID, Draft{Text: "a <b> & c\nd", Format: FormatSpoiler})
	if spoiler.Body != "[spoiler]" || spoiler.Format != event.FormatHTML ||
		spoiler.FormattedBody != "<span data-mx-spoiler>a &lt;b&gt; &amp; c<br>d</span>" {
		t.Errorf("/spoiler: %+v", spoiler)
	}
	if got, ok := SpoilerText(spoiler.FormattedBody); !ok || got != "a <b> & c\nd" {
		t.Errorf("SpoilerText: %q %v", got, ok)
	}
	if _, ok := SpoilerText("<span data-mx-spoiler>a</span> b <span>c</span>"); ok {
		t.Error("SpoilerText: took a part of a message")
	}
}

func TestNoPlaintextBeforeCrypto(t *testing.T) {
	sent := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		sent = true
		_, _ = w.Write([]byte(`{"event_id":"$x"}`))
	}))
	defer srv.Close()
	c := testClient(t)
	c.cli.HomeserverURL, _ = url.Parse(srv.URL)
	c.applyRoom(roomID, roomUpdate{state: events(t, `{"type":"m.room.encryption","state_key":"","content":{"algorithm":"m.megolm.v1.aes-sha2"}}`)})

	for _, d := range []Draft{{Text: "secret", Format: FormatPlain}, {Text: "edit", Format: FormatPlain, EditOf: "$1"}} {
		if err := c.Send(context.Background(), roomID.String(), d); !errors.Is(err, errNoCrypto) {
			t.Errorf("send %q: err %v, want errNoCrypto", d.Text, err)
		}
	}
	if sent || len(c.Timeline(roomID.String())) != 0 {
		t.Error("message went out, or left an echo, without encryption")
	}
}

func TestNoPlaintextWhenStateStoreDisagrees(t *testing.T) {
	sent := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		sent = true
		_, _ = w.Write([]byte(`{"event_id":"$x"}`))
	}))
	defer srv.Close()
	c := testClient(t)
	c.cli.HomeserverURL, _ = url.Parse(srv.URL)
	c.crypto = &cryptohelper.CryptoHelper{}          // Crypto "running"...
	c.cli.StateStore = mautrix.NewMemoryStateStore() // ...but mautrix doesn't know the room is encrypted
	c.applyRoom(roomID, roomUpdate{state: events(t, `{"type":"m.room.encryption","state_key":"","content":{"algorithm":"m.megolm.v1.aes-sha2"}}`)})
	if err := c.Send(context.Background(), roomID.String(), Draft{Text: "secret", Format: FormatPlain}); !errors.Is(err, errNoCrypto) || sent {
		t.Errorf("err %v, sent %v: want errNoCrypto and nothing sent", err, sent)
	}
}

func TestTimelineCopiesReactions(t *testing.T) {
	c := testClient(t)
	c.applyRoom(roomID, roomUpdate{Timeline: events(t,
		`{"type":"m.room.message","event_id":"$1","sender":"@bob:example.org","origin_server_ts":1000,"content":{"msgtype":"m.text","body":"hello"}}`,
		`{"type":"m.reaction","event_id":"$r1","sender":"@bob:example.org","origin_server_ts":2000,"content":{"m.relates_to":{"rel_type":"m.annotation","event_id":"$1","key":"+1"}}}`)})
	snap := c.Timeline(roomID.String()) // What the UI renders, without c.mu
	c.applyRoom(roomID, roomUpdate{Timeline: events(t,
		`{"type":"m.reaction","event_id":"$r2","sender":"@carol:example.org","origin_server_ts":3000,"content":{"m.relates_to":{"rel_type":"m.annotation","event_id":"$1","key":"+1"}}}`)})
	if n := len(snap[0].Reactions[0].Events); n != 1 {
		t.Errorf("sync changed the UI's copy: %d reactions", n)
	}
}

func TestOlderEditDoesNotWin(t *testing.T) {
	c := testClient(t)
	// The newest edit arrives by sync, before its target is loaded
	c.applyRoom(roomID, roomUpdate{Timeline: events(t,
		`{"type":"m.room.message","event_id":"$e2","sender":"@bob:example.org","origin_server_ts":3000,"content":{"msgtype":"m.text","body":"* v2","m.new_content":{"msgtype":"m.text","body":"v2"},"m.relates_to":{"rel_type":"m.replace","event_id":"$1"}}}`)})
	// Back-pagination brings the older edit, then the target
	r := c.rooms[roomID]
	older := events(t,
		`{"type":"m.room.message","event_id":"$e1","sender":"@bob:example.org","origin_server_ts":2000,"content":{"msgtype":"m.text","body":"* v1","m.new_content":{"msgtype":"m.text","body":"v1"},"m.relates_to":{"rel_type":"m.replace","event_id":"$1"}}}`)
	parse(older[0])
	c.applyRelations(r, older)
	r.Timeline = append([]Message{{ID: "$1", Sender: "@bob:example.org", Kind: KindText, Body: "v0"}}, r.Timeline...)
	c.retryPending(r)
	if got := r.find("$1").Body; got != "v2" {
		t.Errorf("shows %q, want the newest edit v2", got)
	}
}

func TestDeletedReason(t *testing.T) {
	c := testClient(t)
	bundled := strings.TrimSuffix(textEvent("$2", "bob", 2000, "", ""), "}") +
		`,"unsigned":{"redacted_because":{"type":"m.room.redaction","event_id":"$y","sender":"@carol:example.org","content":{"reason":"off topic"}}}}`
	c.applyRoom(roomID, roomUpdate{Timeline: events(t, textEvent("$1", "bob", 1000, "buy", ""), bundled, textEvent("$3", "bob", 3000, "oops", ""),
		`{"type":"m.room.redaction","event_id":"$x","sender":"@carol:example.org","origin_server_ts":4000,"redacts":"$1","content":{"reason":"spam\n\u001b[31mred"}}`,
		`{"type":"m.room.redaction","event_id":"$z","sender":"@bob:example.org","origin_server_ts":5000,"content":{"redacts":"$3"}}`)})
	for i, want := range []string{"message deleted: spam [31mred", "message deleted: off topic", "message deleted"} {
		if got := c.Timeline(roomID.String())[i]; got.Kind != KindRedacted || got.Body != want {
			t.Errorf("message %d: %q, want %q", i, got.Body, want)
		}
	}
}

func TestRedactAndReportSendTheReason(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Reason string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		got = append(got, strings.Split(r.URL.Path, "/")[6]+" "+body.Reason)
		_, _ = w.Write([]byte(`{"event_id":"$x"}`))
	}))
	defer srv.Close()
	c, err := New(config.Account{Homeserver: srv.URL, UserID: "@me:example.org", AccessToken: "x"}, func(any) {})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := errors.Join(c.Redact(ctx, roomID.String(), "$1", "spam"), c.Report(ctx, roomID.String(), "$1", "abuse")); err != nil {
		t.Fatal(err)
	}
	if want := []string{"redact spam", "report abuse"}; !slices.Equal(got, want) {
		t.Errorf("sent %q, want %q", got, want)
	}
}

func TestParseLink(t *testing.T) {
	for href, want := range map[string]string{
		"https://matrix.to/#/#dev:x.org":                     "#dev:x.org  []",
		"https://matrix.to/#/%23dev%3Ax.org?via=y.org":       "#dev:x.org  [y.org]",
		"https://matrix.to/#/!abc:x.org/$ev?via=a.b&via=c.d": "!abc:x.org $ev [a.b c.d]",
		"matrix:roomid/abc:x.org/e/ev":                       "!abc:x.org $ev [x.org]",
		EventLink("!abc:x.org", "$ev"):                       "!abc:x.org $ev [x.org]",
		"https://matrix.to/#/!v12room":                       "!v12room  []",
	} {
		link, ok := ParseLink(href)
		if got := fmt.Sprint(link.Room, " ", link.Event, " ", link.Via); !ok || got != want {
			t.Errorf("%s: %v %q, want %q", href, ok, got, want)
		}
	}
	for _, href := range []string{"https://matrix.to/#/@bob:x.org", "https://matrix.to/", "https://a.b/#/#dev:x.org", "matrix:r/", ""} {
		if link, ok := ParseLink(href); ok {
			t.Errorf("%s: %+v", href, link)
		}
	}
}
