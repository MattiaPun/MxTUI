package matrix

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/MattiaPun/MxTUI/internal/config"
	"github.com/MattiaPun/MxTUI/internal/mediacache"
	"maunium.net/go/mautrix/crypto/attachment"
	"maunium.net/go/mautrix/event"
)

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// mediaServer keeps uploads and serves them; files adds more by ID.
type mediaServer struct {
	mu    sync.Mutex
	files map[string][]byte
	gets  []string // Paths of the downloads
	sent  map[string]any
	// The body of the last profile change
	profile map[string]string
}

func (s *mediaServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fail := func(code int, body string) {
		w.WriteHeader(code)
		_, _ = io.WriteString(w, body)
	}
	switch {
	case strings.HasSuffix(r.URL.Path, "/avatar_url"):
		_ = json.NewDecoder(r.Body).Decode(&s.profile)
		_, _ = io.WriteString(w, `{}`)
	case strings.HasSuffix(r.URL.Path, "/media/config"):
		_, _ = io.WriteString(w, `{"m.upload.size":5000}`)
	case strings.HasSuffix(r.URL.Path, "/upload"):
		data, _ := io.ReadAll(r.Body)
		s.files["up"] = data
		_, _ = io.WriteString(w, `{"content_uri":"mxc://example.org/up"}`)
	case strings.Contains(r.URL.Path, "/send/"):
		_ = json.NewDecoder(r.Body).Decode(&s.sent)
		_, _ = io.WriteString(w, `{"event_id":"$sent"}`)
	case strings.Contains(r.URL.Path, "/thumbnail/"):
		s.gets = append(s.gets, r.URL.Path)
		if data, ok := s.files["thumb-"+filepath.Base(r.URL.Path)]; ok {
			_, _ = w.Write(data)
			return
		}
		fail(http.StatusBadRequest, `{"errcode":"M_UNKNOWN"}`)
	case strings.Contains(r.URL.Path, "/v1/media/") && strings.HasSuffix(r.URL.Path, "/old"):
		fail(http.StatusNotFound, `{"errcode":"M_UNRECOGNIZED"}`)
	case strings.Contains(r.URL.Path, "/download/"):
		s.gets = append(s.gets, r.URL.Path)
		data, ok := s.files[filepath.Base(r.URL.Path)]
		if !ok {
			fail(http.StatusNotFound, `{"errcode":"M_NOT_FOUND"}`)
			return
		}
		_, _ = w.Write(data)
	default:
		fail(http.StatusNotFound, `{"errcode":"M_UNRECOGNIZED"}`)
	}
}

func mediaClient(t *testing.T) (*Client, *mediaServer) {
	t.Helper()
	s := &mediaServer{files: map[string][]byte{}}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	c, err := New(config.Account{Homeserver: srv.URL, UserID: "@me:example.org", AccessToken: "x"}, func(any) {})
	if err != nil {
		t.Fatal(err)
	}
	c.media = mediacache.New(t.TempDir(), 1<<20)
	return c, s
}

func TestAvatarFile(t *testing.T) {
	c, s := mediaClient(t)
	s.files["thumb-face"] = pngBytes(t, 8, 8)
	path, err := c.AvatarFile(context.Background(), "mxc://example.org/face")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if img, err := decodeImage(data); err != nil || img.Bounds().Dx() != 8 {
		t.Errorf("%s: %v", path, err)
	}
	if path, err = c.AvatarFile(context.Background(), "mxc://example.org/none"); err == nil || path != "" {
		t.Errorf("missing avatar: %q", path)
	}
}

func TestPreview(t *testing.T) {
	c, s := mediaClient(t)
	ctx := context.Background()

	s.files["pic"] = pngBytes(t, 30, 20)
	m := &Media{Type: "image", URL: "mxc://example.org/pic"}
	for range 2 { // No thumbnail: the picture itself, the second time from the cache
		img, err := c.Preview(ctx, m)
		if err != nil || img.Bounds().Dx() != 30 {
			t.Fatalf("preview: %v %v", img, err)
		}
	}
	downloads := 0
	for _, path := range s.gets {
		if strings.Contains(path, "/download/") {
			downloads++
		}
	}
	if downloads != 1 {
		t.Errorf("%d downloads, want one: %v", downloads, s.gets)
	}

	s.files["old"] = s.files["pic"]
	if _, err := c.Preview(ctx, &Media{Type: "image", URL: "mxc://example.org/old"}); err != nil {
		t.Errorf("server without authenticated media: %v", err)
	}

	// Garbage must not stay in the cache
	s.files["bad"] = []byte("<html>log in to the hotel wifi</html>")
	bad := &Media{Type: "image", URL: "mxc://example.org/bad"}
	if _, err := c.Preview(ctx, bad); err == nil {
		t.Error("decoded a web page")
	}
	s.files["bad"] = s.files["pic"]
	if _, err := c.Preview(ctx, bad); err != nil {
		t.Errorf("garbage was cached: %v", err)
	}

	huge := pngBytes(t, 1, 1)
	copy(huge[16:24], []byte{0, 1, 0, 0, 0, 1, 0, 0}) // 65536x65536 in the header
	s.files["huge"] = huge
	if _, err := c.Preview(ctx, &Media{Type: "image", URL: "mxc://example.org/huge"}); err == nil {
		t.Error("decoded a decompression bomb")
	}
	for _, url := range []string{"", "https://example.org/x", "mxc://example.org", "mxc://example.org/../x", "mxc://../x"} {
		if _, err := c.Avatar(ctx, url); err == nil {
			t.Errorf("accepted %q", url)
		}
	}
}

func TestEncryptedMedia(t *testing.T) {
	c, s := mediaClient(t)
	ctx := context.Background()
	config.AppConfig.App.DownloadDir = t.TempDir()
	defer func() { config.AppConfig.App.DownloadDir = "" }()

	file := attachment.NewEncryptedFile()
	s.files["enc"] = pngBytes(t, 8, 8)
	file.EncryptInPlace(s.files["enc"])
	raw, _ := json.Marshal(event.EncryptedFileInfo{EncryptedFile: *file, URL: "mxc://example.org/enc"})
	m := &Media{Type: "image", Name: "a.png", URL: "mxc://example.org/enc", File: raw}
	for range 2 {
		if _, err := c.Preview(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	path, err := c.SaveMedia(ctx, m)
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); !bytes.Equal(data, pngBytes(t, 8, 8)) {
		t.Error("saved file differs")
	}

	// The thumbnail of a video in an encrypted room may be plain
	s.files["thumb"] = pngBytes(t, 4, 4)
	video := &Media{Type: "video", URL: m.URL, File: raw, Thumb: "mxc://example.org/thumb"}
	if img, err := c.Preview(ctx, video); err != nil || img.Bounds().Dx() != 4 {
		t.Errorf("plain thumbnail: %v", err)
	}

	s.files["enc"][3] ^= 1
	c.media.Clear()
	if _, err := c.Preview(ctx, m); err == nil {
		t.Error("showed a tampered picture")
	}
	if _, err := c.SaveMedia(ctx, m); err == nil {
		t.Error("saved a tampered file")
	}
	if entries, _ := os.ReadDir(config.AppConfig.App.DownloadDir); len(entries) != 1 {
		t.Errorf("left files behind: %v", entries)
	}
	for _, broken := range []string{`{}`, `{"v":"v2","key":{"k":"x"}}`, `7`} {
		m.File = json.RawMessage(broken)
		if _, err := c.SaveMedia(ctx, m); err == nil {
			t.Errorf("accepted keys %s", broken)
		}
		if _, err := c.Preview(ctx, m); err == nil {
			t.Errorf("accepted keys %s", broken)
		}
	}
}

func TestSaveNeverReplaces(t *testing.T) {
	c, s := mediaClient(t)
	dir := t.TempDir()
	config.AppConfig.App.DownloadDir = dir
	defer func() { config.AppConfig.App.DownloadDir = "" }()
	s.files["f"] = []byte("new")
	if err := os.WriteFile(filepath.Join(dir, "a.tar.gz"), []byte("mine"), 0600); err != nil {
		t.Fatal(err)
	}
	m := &Media{Type: "file", Name: "../../a.tar.gz", URL: "mxc://example.org/f"}
	path, err := c.SaveMedia(context.Background(), m)
	if err != nil || path != filepath.Join(dir, "a.tar (1).gz") {
		t.Errorf("saved to %q: %v", path, err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "a.tar.gz")); string(data) != "mine" {
		t.Error("replaced a file")
	}
}

func TestFileName(t *testing.T) {
	long := strings.Repeat("é", 200)
	tests := []struct {
		media Media
		want  string
	}{
		{Media{Name: "photo.jpg"}, "photo.jpg"},
		{Media{Name: "/etc/passwd"}, "passwd"},
		{Media{Name: `C:\x\evil.exe`}, "evil.exe"},
		{Media{Name: "..", Type: "image", Mime: "image/jpeg"}, "image.jpg"},
		{Media{Name: ".bashrc"}, "bashrc"},
		{Media{Name: "--help"}, "help"},
		{Media{Name: "a\x1b[31m\n.png"}, "a[31m .png"},
		{Media{Name: "cod\u202egnp.exe"}, "codgnp.exe"},
		{Media{Name: ""}, "file"},
		{Media{Name: long + ".png"}, strings.Repeat("é", 75) + ".png"},
	}
	for _, tt := range tests {
		if got := fileName(&tt.media); got != tt.want {
			t.Errorf("%q: got %q, want %q", tt.media.Name, got, tt.want)
		}
	}
}

func TestOpenOnlySafeTypes(t *testing.T) {
	c, s := mediaClient(t)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	ctx := context.Background()
	s.files["f"] = pngBytes(t, 2, 2)
	path, err := c.OpenMedia(ctx, &Media{Type: "file", Name: "run.desktop", URL: "mxc://example.org/f"})
	if err != nil || filepath.Base(path) != "run.png" {
		t.Errorf("opened %q: %v", path, err)
	}
	for _, body := range []string{"<html><script>", "\x7fELF\x02\x01", "PK\x03\x04", `<?xml version="1.0"?><svg/>`} {
		s.files["f"] = []byte(body)
		if path, err := c.OpenMedia(ctx, &Media{Type: "image", Name: "a.png", Mime: "image/png", URL: "mxc://example.org/f"}); err == nil {
			t.Errorf("opened %q as %s", body, path)
		}
	}
}

func TestUpload(t *testing.T) {
	c, s := mediaClient(t)
	ctx := context.Background()
	dir := t.TempDir()
	file := func(name string, data []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	c.applyRoom(roomID, roomUpdate{})

	if err := c.Upload(ctx, roomID.String(), file("a.PNG", pngBytes(t, 30, 20)), Draft{Thread: "$root"}); err != nil {
		t.Fatal(err)
	}
	info, _ := s.sent["info"].(map[string]any)
	rel, _ := s.sent["m.relates_to"].(map[string]any)
	if s.sent["msgtype"] != "m.image" || s.sent["url"] != "mxc://example.org/up" || info["w"] != 30.0 || rel["event_id"] != "$root" {
		t.Errorf("sent %v", s.sent)
	}
	msgs := c.Thread(roomID.String(), "$root")
	if len(msgs) != 1 || msgs[0].ID != "$sent" || msgs[0].Pending || msgs[0].Media.URL == "" || msgs[0].Media.Name != "a.PNG" {
		t.Errorf("echo: %+v", msgs)
	}

	for _, path := range []string{dir, file("empty", nil), file("big", make([]byte, 5001)), filepath.Join(dir, "missing")} {
		if err := c.Upload(ctx, roomID.String(), path, Draft{}); err == nil {
			t.Errorf("uploaded %s", path)
		}
	}
	c.rooms[roomID].Encrypted = true
	s.files = map[string][]byte{}
	if err := c.Upload(ctx, roomID.String(), file("secret", []byte("x")), Draft{}); err == nil || len(s.files) != 0 {
		t.Error("uploaded to an encrypted room without encryption")
	}
	if n := len(c.rooms[roomID].Timeline); n != 1 {
		t.Errorf("%d messages, want no echo of failed uploads", n)
	}
}

func TestSetAvatar(t *testing.T) {
	c, s := mediaClient(t)
	ctx := context.Background()
	dir := t.TempDir()
	file := func(name string, data []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	for _, path := range []string{file("a.txt", []byte("x")), file("fake.png", []byte("x")), file("big.png", make([]byte, 5001))} {
		if err := c.SetAvatar(ctx, path); err == nil || len(s.files) != 0 || s.profile != nil {
			t.Errorf("uploaded %s", path)
		}
	}
	data := pngBytes(t, 3, 2)
	if err := c.SetAvatar(ctx, file("face.png", data)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(s.files["up"], data) || s.profile["avatar_url"] != "mxc://example.org/up" {
		t.Errorf("profile %v", s.profile)
	}
}

func TestUploadCaption(t *testing.T) {
	c, s := mediaClient(t)
	old := config.AppConfig.App.Markdown
	config.AppConfig.App.Markdown = true
	t.Cleanup(func() { config.AppConfig.App.Markdown = old })
	ctx := context.Background()
	c.applyRoom(roomID, roomUpdate{})
	if err := c.UploadData(ctx, roomID.String(), "b.png", pngBytes(t, 3, 2), Draft{Text: "**look** @bob:example.org"}); err != nil {
		t.Fatal(err)
	}
	mentions, _ := s.sent["m.mentions"].(map[string]any)
	if html, _ := s.sent["formatted_body"].(string); s.sent["filename"] != "b.png" || s.sent["msgtype"] != "m.image" ||
		s.sent["format"] != "org.matrix.custom.html" || !strings.Contains(html, "<strong>look</strong>") || fmt.Sprint(mentions["user_ids"]) != "[@bob:example.org]" {
		t.Errorf("sent %v", s.sent)
	}
	if echo := c.Timeline(roomID.String()); len(echo) != 1 || echo[0].Media.Name != "b.png" || !strings.Contains(echo[0].Media.Caption, "look") {
		t.Errorf("echo: %+v", echo)
	}
	if err := c.UploadData(ctx, roomID.String(), "big.png", make([]byte, 5001), Draft{}); err == nil {
		t.Error("uploaded too much data")
	}
}

func TestMediaContent(t *testing.T) {
	c := testClient(t)
	c.applyRoom(roomID, roomUpdate{Timeline: events(t,
		`{"type":"m.room.message","event_id":"$1","sender":"@bob:example.org","content":{"msgtype":"m.image","body":"look","filename":"a\u001b.png","url":"mxc://x/y","info":{"w":-5,"h":7,"size":-1,"mimetype":"image/png"}}}`,
		`{"type":"m.sticker","event_id":"$2","sender":"@bob:example.org","content":{"body":"wave","url":"mxc://x/z"}}`,
		`{"type":"m.room.message","event_id":"$3","sender":"@bob:example.org","content":{"msgtype":"m.file","body":"b.txt"}}`)})
	got := c.Timeline(roomID.String())
	if m := got[0].Media; m.Name != "a.png" || m.Caption != "look" || m.Width != 0 || m.Height != 7 || m.Size != 0 {
		t.Errorf("image: %+v", m)
	}
	if m := got[1].Media; m.Type != "sticker" || !m.HasPreview() {
		t.Errorf("sticker: %+v", m)
	}
	if got[2].Kind != KindMedia || got[2].Media.HasPreview() || got[2].Body != "[file] b.txt" {
		t.Errorf("file: %+v", got[2])
	}
}

func TestSetAvatarFailures(t *testing.T) {
	c, s := mediaClient(t)
	dir := t.TempDir()
	for name, data := range map[string][]byte{"missing.png": nil, "empty.png": {}, "note.txt": []byte("text"), "big.png": make([]byte, 6000)} {
		path := filepath.Join(dir, name)
		if data != nil {
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
		}
		if c.SetAvatar(context.Background(), path) == nil || s.profile != nil || len(s.files) != 0 {
			t.Errorf("%s: uploaded", name)
		}
	}
	// A folder, and a server that does not take the upload
	if c.SetAvatar(context.Background(), dir) == nil {
		t.Error("a folder")
	}
	path := filepath.Join(dir, "a.png")
	if err := os.WriteFile(path, pngBytes(t, 2, 2), 0600); err != nil {
		t.Fatal(err)
	}
	if c.SetAvatar(canceled(), path) == nil || s.profile != nil {
		t.Error("set although the upload failed")
	}
}

func TestNames(t *testing.T) {
	c := testClient(t)
	c.applyRoom(roomID, roomUpdate{state: events(t, `{"type":"m.room.member","state_key":"@me:example.org","content":{"membership":"join","displayname":"Mia"}}`)})
	for got, want := range map[string]string{
		c.MyName(roomID.String()):                "Mia",
		c.MyName("!other:example.org"):           "me",
		c.Name(roomID.String(), "@bob:x.org"):    "bob",
		c.Name("!other:example.org", "@e:x.org"): "e",
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
