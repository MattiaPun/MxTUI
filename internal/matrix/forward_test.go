package matrix

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/MattiaPun/MxTUI/internal/config"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto/cryptohelper"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/format"
	"maunium.net/go/mautrix/id"
)

func TestForwardDropsMentions(t *testing.T) {
	md := func(s string) event.MessageEventContent { return format.RenderMarkdown(s, true, false) }
	html := func(body, formatted string) event.MessageEventContent {
		return event.MessageEventContent{Body: body, Format: event.FormatHTML, FormattedBody: formatted}
	}
	for name, tc := range map[string]struct {
		in         event.MessageEventContent
		body, html string
	}{
		"markdown":   {md("[Bob](https://matrix.to/#/@bob:x.org): see [docs](https://a.b)"), "Bob: see [docs](https://a.b)", `Bob: see <a href="https://a.b">docs</a>`},
		"matrix uri": {html("Eve", `<a href="matrix:u/eve:x.org"><b>Eve</b></a>`), "**Eve**", "<b>Eve</b>"},
		"slash":      {md("[Bob](https://matrix.to/#/@a/b:x.org)"), "Bob", "Bob"},
		"slash uri":  {html("x", `<a href="matrix:u/a/b:x.org">x</a>`), "x", "x"},
		"encoded":    {html("x", `<a href="https://matrix.to/#/%40a%2Fb%3Ax.org">x</a>`), "x", "x"},
		"formatting": {md("[**Bob**](https://matrix.to/#/@bob:x.org)"), "**Bob**", "<strong>Bob</strong>"},
		"escapes":    {md(`[a\_b](https://matrix.to/#/@a_b:x.org) hi`), "a_b hi", "a_b hi"},
		"room link":  {md("[r](https://matrix.to/#/%23r:x.org)"), "#r:x.org", `<a href="https://matrix.to/#/%23r:x.org">r</a>`},
		// Unpilling the user must not cost the other links their labels
		"labels": {md("[Bob](https://matrix.to/#/@bob:x.org) [r](https://matrix.to/#/%23r:x.org) [e](https://matrix.to/#/!r:x.org/$e)"), "Bob [r](https://matrix.to/#/%23r:x.org) [e](https://matrix.to/#/!r:x.org/$e)", `Bob <a href="https://matrix.to/#/%23r:x.org">r</a> <a href="https://matrix.to/#/!r:x.org/$e">e</a>`},
	} {
		unpill(&tc.in)
		if tc.in.Body != tc.body || tc.in.FormattedBody != tc.html {
			t.Errorf("%s: %q %q", name, tc.in.Body, tc.in.FormattedBody)
		}
	}
}

// Somebody else's /me must not turn into ours.
func TestForwardEmote(t *testing.T) {
	c, s := mediaClient(t)
	c.applyRoom("!to:example.org", roomUpdate{})
	emote := func(id, sender string, ts int, extra string) string {
		return fmt.Sprintf(`{"type":"m.room.message","event_id":%q,"sender":"@%s:example.org","origin_server_ts":%d,"content":{"msgtype":"m.emote","body":"waves"%s}}`, id, sender, ts, extra)
	}
	c.applyRoom(roomID, roomUpdate{Timeline: events(t,
		emote("$1", "bob", 1000, ""),
		emote("$2", "bob", 2000, `,"format":"org.matrix.custom.html","formatted_body":"<b>waves</b>"`),
		emote("$3", "me", 3000, ""))})
	for id, want := range map[string][3]any{
		"$1": {"m.text", "* bob waves", nil},
		"$2": {"m.text", "* bob waves", "* bob <b>waves</b>"},
		"$3": {"m.emote", "waves", nil},
	} {
		s.sent = nil
		if err := c.Forward(context.Background(), roomID.String(), id, "!to:example.org"); err != nil {
			t.Fatal(err)
		}
		if got := [3]any{s.sent["msgtype"], s.sent["body"], s.sent["formatted_body"]}; got != want {
			t.Errorf("%s: %v", id, got)
		}
	}
}

func TestForward(t *testing.T) {
	c, s := mediaClient(t)
	ctx := context.Background()
	const to = "!to:example.org"
	c.applyRoom(to, roomUpdate{})
	c.applyRoom(roomID, roomUpdate{Timeline: events(t,
		`{"type":"m.room.message","event_id":"$1","sender":"@bob:example.org","origin_server_ts":1000,"content":{"msgtype":"m.text","body":"> <@me:example.org> q\n\nold","format":"org.matrix.custom.html","formatted_body":"<mx-reply>q</mx-reply>old","m.mentions":{"user_ids":["@me:example.org"]},"m.relates_to":{"rel_type":"m.thread","event_id":"$0","m.in_reply_to":{"event_id":"$0"}}}}`,
		`{"type":"m.room.message","event_id":"$2","sender":"@bob:example.org","origin_server_ts":2000,"content":{"msgtype":"m.text","body":"* new","m.new_content":{"msgtype":"m.text","body":"new","format":"org.matrix.custom.html","formatted_body":"<b>new</b>"},"m.relates_to":{"rel_type":"m.replace","event_id":"$1"}}}`,
		`{"type":"m.room.message","event_id":"$3","sender":"@bob:example.org","origin_server_ts":3000,"content":{"msgtype":"m.image","body":"look","filename":"a.png","file":{"url":"mxc://x/enc","v":"v2","iv":"aXY","key":{"kty":"oct","alg":"A256CTR","ext":true,"k":"a2V5","key_ops":["encrypt","decrypt"]},"hashes":{"sha256":"aGFzaA"}},"info":{"mimetype":"image/png","size":9,"w":3,"h":2,"thumbnail_url":"mxc://x/thumb"}}}`,
		`{"type":"m.room.message","event_id":"$4","sender":"@bob:example.org","origin_server_ts":4000,"content":{"msgtype":"m.file","body":"b.txt","url":"mxc://x/plain"}}`,
		`{"type":"m.sticker","event_id":"$5","sender":"@bob:example.org","origin_server_ts":5000,"content":{"body":"wave","url":"mxc://x/s"}}`,
		`{"type":"m.room.message","event_id":"$6","sender":"@bob:example.org","origin_server_ts":6000,"content":{}}`,
	)})

	send := func(id string) map[string]any {
		t.Helper()
		s.sent = nil
		if err := c.Forward(ctx, roomID.String(), id, to); err != nil {
			t.Fatal(err)
		}
		return s.sent
	}
	// The newest version, and nothing that ties it to the original
	want := map[string]any{"msgtype": "m.text", "body": "new", "format": "org.matrix.custom.html", "formatted_body": "<b>new</b>", "m.mentions": map[string]any{}}
	if got := send("$1"); !reflect.DeepEqual(got, want) {
		t.Errorf("text: %v", got)
	}

	// Encrypted files keep their keys, and nothing is uploaded again
	got := send("$3")
	file, _ := got["file"].(map[string]any)
	info, _ := got["info"].(map[string]any)
	if got["url"] != nil || file["url"] != "mxc://x/enc" || file["iv"] != "aXY" || file["key"].(map[string]any)["k"] != "a2V5" ||
		got["body"] != "look" || got["filename"] != "a.png" || got["msgtype"] != "m.image" || info["w"] != 3.0 || info["thumbnail_url"] != "mxc://x/thumb" {
		t.Errorf("encrypted file: %v", got)
	}
	if got := send("$4"); got["url"] != "mxc://x/plain" || got["file"] != nil || got["body"] != "b.txt" || got["msgtype"] != "m.file" {
		t.Errorf("plain file: %v", got)
	}
	if got := send("$5"); got["msgtype"] != nil || got["url"] != "mxc://x/s" || got["body"] != "wave" {
		t.Errorf("sticker: %v", got)
	}
	if len(s.files) != 0 {
		t.Error("uploaded")
	}

	for _, id := range []string{"$6", "$gone"} { // Deleted, not loaded
		s.sent = nil
		if err := c.Forward(ctx, roomID.String(), id, to); err == nil || s.sent != nil {
			t.Errorf("forwarded %s: %v", id, s.sent)
		}
	}
	// Never in clear text into an encrypted room
	c.rooms[to].Encrypted = true
	if err := c.Forward(ctx, roomID.String(), "$1", to); err == nil || s.sent != nil {
		t.Error("sent to an encrypted room without encryption")
	}
}

// The echo in the target shows the file, and a failed send takes it back.
func TestForwardEcho(t *testing.T) {
	const to = id.RoomID("!to:example.org")
	var echo Message
	var c *Client
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if msgs := c.Timeline(to.String()); len(msgs) == 1 { // While it is sent
			echo = msgs[0]
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"errcode":"M_FORBIDDEN"}`))
	}))
	defer srv.Close()
	c, err := New(config.Account{Homeserver: srv.URL, UserID: "@me:example.org", AccessToken: "x"}, func(any) {})
	if err != nil {
		t.Fatal(err)
	}
	c.applyRoom(to, roomUpdate{})
	c.applyRoom(roomID, roomUpdate{Timeline: events(t,
		`{"type":"m.room.message","event_id":"$img","sender":"@bob:example.org","origin_server_ts":1000,"content":{"msgtype":"m.image","body":"a.png","url":"mxc://x/i"}}`,
		`{"type":"m.sticker","event_id":"$sticker","sender":"@bob:example.org","origin_server_ts":2000,"content":{"body":"wave","url":"mxc://x/s"}}`,
	)})
	for eventID, media := range map[string]string{"$img": "image", "$sticker": "sticker"} {
		echo = Message{}
		if err := c.Forward(context.Background(), roomID.String(), eventID, to.String()); err == nil {
			t.Fatal("no error")
		}
		if !echo.Pending || echo.Kind != KindMedia || echo.Media == nil || echo.Media.Type != media {
			t.Errorf("%s: echo %+v", eventID, echo)
		}
		if left := c.Timeline(to.String()); len(left) != 0 {
			t.Errorf("%s: the echo stays: %+v", eventID, left)
		}
	}
}

func TestForwardContent(t *testing.T) {
	media := func(m Media) *Message { return &Message{ID: "$1", Kind: KindMedia, Media: &m} }
	for name, msg := range map[string]*Message{
		"pending":       {ID: "t", Pending: true},
		"state":         {ID: "$1", Kind: KindState},
		"no media":      {ID: "$1", Kind: KindMedia},
		"no address":    media(Media{Type: "file"}),
		"bad file":      media(Media{Type: "file", URL: "mxc://x/a", File: json.RawMessage(`[`)}),
		"bad thumbnail": media(Media{Type: "file", URL: "mxc://x/a", ThumbFile: json.RawMessage(`[`)}),
	} {
		if _, _, err := forwardContent(msg); err == nil {
			t.Errorf("%s: forwarded", name)
		}
	}
	if _, content, err := forwardContent(&Message{ID: "$1", Kind: KindNotice, Body: "n"}); err != nil || content.MsgType != event.MsgNotice {
		t.Errorf("notice: %+v %v", content, err)
	}
	msg := media(Media{Type: "video", Name: "a.mp4", Caption: "look", URL: "mxc://x/a", ThumbFile: json.RawMessage(`{"url":"mxc://x/t","v":"v2"}`)})
	msg.HTML = "<b>look</b>"
	_, content, err := forwardContent(msg)
	if err != nil || content.Body != "look" || content.FileName != "a.mp4" || content.FormattedBody != "<b>look</b>" ||
		content.Info.ThumbnailFile == nil || content.Info.ThumbnailFile.URL != "mxc://x/t" || content.Info.ThumbnailURL != "" {
		t.Errorf("caption and thumbnail: %+v %v", content, err)
	}
}

// fakeEncrypter stands in for the crypto helper: it keeps the cleartext.
type fakeEncrypter struct {
	mautrix.CryptoHelper
	plain []string // Event type and content
}

func (f *fakeEncrypter) Encrypt(_ context.Context, _ id.RoomID, evtType event.Type, content any) (*event.EncryptedEventContent, error) {
	data, err := json.Marshal(content)
	f.plain = append(f.plain, evtType.Type+" "+string(data))
	return &event.EncryptedEventContent{Algorithm: id.AlgorithmMegolmV1, MegolmCiphertext: []byte("sealed")}, err
}

// With crypto running, everything we send into an encrypted room is encrypted.
func TestSendIntoEncryptedRoom(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		_, _ = w.Write([]byte(`{"event_id":"$sent"}`))
	}))
	defer srv.Close()
	c, err := New(config.Account{Homeserver: srv.URL, UserID: "@me:example.org", AccessToken: "x"}, func(any) {})
	if err != nil {
		t.Fatal(err)
	}
	encrypter := &fakeEncrypter{}
	store := mautrix.NewMemoryStateStore()
	c.crypto, c.cli.Crypto, c.cli.StateStore = &cryptohelper.CryptoHelper{}, encrypter, store
	ctx := context.Background()
	if err := store.SetEncryptionEvent(ctx, roomID, &event.EncryptionEventContent{Algorithm: id.AlgorithmMegolmV1}); err != nil {
		t.Fatal(err)
	}
	c.applyRoom(roomID, roomUpdate{
		state:    events(t, `{"type":"m.room.encryption","state_key":"","content":{"algorithm":"m.megolm.v1.aes-sha2"}}`),
		Timeline: events(t, textEvent("$1", "bob", 1000, "secret", "")),
	})
	for name, send := range map[string]func() error{
		"forward": func() error { return c.Forward(ctx, roomID.String(), "$1", roomID.String()) },
		"poll":    func() error { return c.Send(ctx, roomID.String(), Draft{Poll: []string{"q", "a", "b"}}) },
		"vote":    func() error { return c.Vote(ctx, roomID.String(), "$p", []string{"1"}) },
		"end":     func() error { return c.EndPoll(ctx, roomID.String(), "$p") },
	} {
		paths, encrypter.plain = nil, nil
		if err := send(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(paths) != 1 || !strings.Contains(paths[0], "/send/m.room.encrypted/") || len(encrypter.plain) != 1 {
			t.Errorf("%s: sent to %v, encrypted %v", name, paths, encrypter.plain)
		}
	}
}
