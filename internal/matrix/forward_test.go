package matrix

import (
	"context"
	"reflect"
	"testing"

	"maunium.net/go/mautrix/format"
)

func TestForwardDropsMentions(t *testing.T) {
	content := format.RenderMarkdown("[Bob](https://matrix.to/#/@bob:x.org): see [docs](https://a.b)", true, false)
	content.FormattedBody += ` <a href="matrix:u/eve:x.org"><b>Eve</b></a>`
	unpill(&content)
	if want := "Bob: see [docs](https://a.b)"; content.Body != want {
		t.Errorf("body %q", content.Body)
	}
	if want := `Bob: see <a href="https://a.b">docs</a> <b>Eve</b>`; content.FormattedBody != want {
		t.Errorf("html %q", content.FormattedBody)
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
