package matrix

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/MattiaPun/MxTUI/internal/config"
	"github.com/MattiaPun/MxTUI/internal/mediacache"
	_ "golang.org/x/image/webp"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto/attachment"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

const (
	maxPreviewBytes  = 20 << 20  // Larger pictures get no preview
	maxPreviewPixels = 40e6      // Small files can hold huge pictures
	maxUploadBytes   = 500 << 20 // When the server names no limit
)

// mediaHTTP has no timeout: the contexts of the callers limit transfers, and
// a large file takes longer than any API call.
var mediaHTTP = &http.Client{}

func cacheDir() (string, error) {
	dir, err := os.UserCacheDir()
	return filepath.Join(dir, "mxtui"), err
}

// mediaCache is the disk cache from the config, nil when it is off.
func mediaCache() (*mediacache.Cache, error) {
	conf := config.AppConfig.Cache.Media
	if !conf.Enabled || conf.MaxSizeMB <= 0 {
		return nil, nil
	}
	dir := conf.Dir
	if dir == "" {
		base, err := cacheDir()
		if err != nil {
			return nil, err
		}
		dir = filepath.Join(base, "media")
	}
	return mediacache.New(config.ExpandHome(dir), int64(conf.MaxSizeMB)<<20), nil
}

// openedDir holds the files handed to other programs, until the next start.
func openedDir() (string, error) {
	base, err := cacheDir()
	return filepath.Join(base, "opened"), err
}

// fillContent sets the kind, text and attachment of a message.
func fillContent(msg *Message, content *event.MessageEventContent) {
	msg.Body, msg.HTML, msg.Media = content.Body, "", nil
	msg.Pills = pills(content)
	if content.Format == event.FormatHTML {
		msg.HTML = content.FormattedBody
	}
	switch content.MsgType {
	case event.MsgNotice:
		msg.Kind = KindNotice
	case event.MsgEmote:
		msg.Kind = KindEmote
	case event.MsgImage, event.MsgFile, event.MsgVideo, event.MsgAudio:
		msg.setMedia(strings.TrimPrefix(string(content.MsgType), "m."), content)
	default:
		msg.Kind = KindText
	}
}

func (m *Message) setMedia(kind string, content *event.MessageEventContent) {
	media := &Media{Type: kind, Name: content.Body, URL: string(content.URL)}
	if content.FileName != "" && content.FileName != content.Body {
		media.Name, media.Caption = content.FileName, content.Body
	}
	if media.Caption == "" {
		m.HTML = "" // It would only repeat the file name
	}
	if content.File != nil {
		media.URL = string(content.File.URL)
		media.File, _ = json.Marshal(content.File)
	}
	if info := content.Info; info != nil {
		media.Mime, media.Size = info.MimeType, int64(max(info.Size, 0))
		media.Width, media.Height = max(info.Width, 0), max(info.Height, 0)
		media.Duration = time.Duration(min(max(info.Duration, 0), 1e12)) * time.Millisecond
		media.Thumb = string(info.ThumbnailURL)
		if info.ThumbnailFile != nil {
			media.Thumb = string(info.ThumbnailFile.URL)
			media.ThumbFile, _ = json.Marshal(info.ThumbnailFile)
		}
	}
	m.Kind, m.Media = KindMedia, media
	m.Body = strings.TrimSpace(fmt.Sprintf("[%s] %s\n%s", kind, media.Name, media.Caption))
}

// --- DOWNLOAD ---

// download opens a file of the media repository. query is set for thumbnails.
func (c *Client) download(ctx context.Context, url, what string, query map[string]string) (io.ReadCloser, error) {
	uri, err := id.ContentURIString(url).Parse()
	if err != nil || uri.IsEmpty() || strings.Contains(uri.FileID, "/") || strings.Trim(uri.FileID, ".") == "" || strings.Trim(uri.Homeserver, ".") == "" {
		return nil, errors.New("no valid media address")
	}
	get := func(u string) (*http.Response, error) {
		_, resp, err := c.cli.MakeFullRequestWithResp(ctx, mautrix.FullRequest{
			Method: http.MethodGet, URL: u, DontReadResponse: true, Client: mediaHTTP, MaxAttempts: 2,
		})
		return resp, err
	}
	resp, err := get(c.cli.BuildURLWithQuery(mautrix.ClientURLPath{"v1", "media", what, uri.Homeserver, uri.FileID}, query))
	if code := errCode(err); code == mautrix.MUnrecognized.ErrCode || code == "" && statusCode(err) == http.StatusNotFound {
		// A server from before authenticated media
		resp, err = get(c.cli.BuildURLWithQuery(mautrix.MediaURLPath{"v3", what, uri.Homeserver, uri.FileID}, query))
	}
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

// picture loads an image through the disk cache, which keeps it as the
// server has it. file holds the decryption keys, if any.
func (c *Client) picture(ctx context.Context, url, what string, query map[string]string, file json.RawMessage) (image.Image, error) {
	key := url + " " + what + " " + query["width"] + "x" + query["height"] + query["method"]
	data, err := c.media.Get(key, func() ([]byte, error) {
		body, err := c.download(ctx, url, what, query)
		if err != nil {
			return nil, err
		}
		defer func() { _ = body.Close() }()
		data, err := io.ReadAll(io.LimitReader(body, maxPreviewBytes+1))
		if err == nil && len(data) > maxPreviewBytes {
			err = errors.New("too large for a preview")
		}
		return data, err
	})
	if err != nil {
		return nil, err
	}
	if file != nil {
		var enc event.EncryptedFileInfo
		if err = json.Unmarshal(file, &enc); err == nil {
			data, err = enc.DecryptInPlaceReturn(data)
		}
	}
	var img image.Image
	if err == nil {
		img, err = decodeImage(data)
	}
	if err != nil {
		c.media.Drop(key) // Such as the login page of a hotel network
	}
	return img, err
}

func thumbQuery(width, height int, method string) map[string]string {
	return map[string]string{"width": strconv.Itoa(width), "height": strconv.Itoa(height), "method": method}
}

// Avatar loads a small square version of a picture.
func (c *Client) Avatar(ctx context.Context, url string) (image.Image, error) {
	return c.picture(ctx, url, "thumbnail", thumbQuery(96, 96, "crop"), nil)
}

// AvatarFile writes an avatar as a PNG for other programs, such as the
// notification server, and returns its path. Like opened files, it is gone
// after the next start.
func (c *Client) AvatarFile(ctx context.Context, url string) (string, error) {
	dir, err := openedDir()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(url))
	path := filepath.Join(dir, "avatar-"+hex.EncodeToString(sum[:16])+".png")
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	img, err := c.Avatar(ctx, url)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, "avatar-*.part")
	if err != nil {
		return "", err
	}
	if err = errors.Join(png.Encode(tmp, img), tmp.Close()); err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return "", err
	}
	return path, nil
}

// HasPreview reports whether Preview can show something for an attachment.
func (m *Media) HasPreview() bool {
	if m.URL == "" {
		return false
	}
	return m.Thumb != "" || m.isPicture() && (m.File == nil || m.Size <= maxPreviewBytes)
}

func (m *Media) isPicture() bool { return m.Type == "image" || m.Type == "sticker" }

// Preview loads a picture of an attachment: the thumbnail its sender made,
// one made by the server, or the picture itself.
func (c *Client) Preview(ctx context.Context, m *Media) (image.Image, error) {
	url, file := m.URL, m.File
	if m.Thumb != "" && (m.File != nil || !m.isPicture()) {
		url, file = m.Thumb, m.ThumbFile
	}
	if file != nil { // The server cannot scale what it cannot read
		return c.picture(ctx, url, "download", nil, file)
	}
	img, err := c.picture(ctx, url, "thumbnail", thumbQuery(640, 480, "scale"), nil)
	if err != nil && ctx.Err() == nil {
		img, err = c.picture(ctx, url, "download", nil, nil)
	}
	return img, err
}

func decodeImage(data []byte) (image.Image, error) {
	conf, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if conf.Width <= 0 || conf.Height <= 0 || int64(conf.Width)*int64(conf.Height) > maxPreviewPixels {
		return nil, errors.New("picture too large")
	}
	decodeMu.Lock()
	defer decodeMu.Unlock()
	img, _, err := image.Decode(bytes.NewReader(data))
	return img, err
}

// decodeMu: the largest picture takes 160 MB until it is scaled down, so
// one at a time.
var decodeMu sync.Mutex

// DownloadDir returns the folder for downloads and makes it if it is missing.
func DownloadDir() (string, error) {
	dir := config.ExpandHome(config.AppConfig.App.DownloadDir)
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, "Downloads")
	}
	return dir, os.MkdirAll(dir, 0755)
}

// SaveMedia downloads an attachment into the download folder and returns its
// path. It never replaces a file.
func (c *Client) SaveMedia(ctx context.Context, m *Media) (string, error) {
	dir, err := DownloadDir()
	if err != nil {
		return "", err
	}
	tmp, err := c.downloadTo(ctx, m, dir)
	if err != nil {
		return "", err
	}
	path, err := moveToFree(tmp, dir, fileName(m))
	if err != nil {
		_ = os.Remove(tmp)
	}
	return path, err
}

// moveToFree renames a file to name, or to "name (1)" and so on when taken.
func moveToFree(tmp, dir, name string) (string, error) {
	ext := filepath.Ext(name)
	for i := 0; ; i++ {
		path := filepath.Join(dir, name)
		if i > 0 {
			path = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), i, ext))
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600) // Reserves the name
		if errors.Is(err, os.ErrExist) && i < 1000 {
			continue
		}
		if err != nil {
			return "", err
		}
		_ = f.Close()
		if err := os.Rename(tmp, path); err != nil {
			_ = os.Remove(path)
			return "", err
		}
		return path, nil
	}
}

// downloadTo writes the decrypted attachment to a new file in dir.
func (c *Client) downloadTo(ctx context.Context, m *Media, dir string) (path string, err error) {
	if m.URL == "" {
		return "", errors.New("not uploaded yet")
	}
	body, err := c.download(ctx, m.URL, "download", nil)
	if err != nil {
		return "", err
	}
	if m.File != nil {
		var enc event.EncryptedFileInfo
		if err := json.Unmarshal(m.File, &enc); err != nil {
			_ = body.Close()
			return "", err
		}
		if err := enc.PrepareForDecryption(); err != nil {
			_ = body.Close()
			return "", err
		}
		body = enc.DecryptStream(body)
	}
	f, err := os.CreateTemp(dir, ".mxtui-*.part")
	if err != nil {
		_ = body.Close()
		return "", err
	}
	_, err = io.Copy(f, body)
	// Closing the stream checks the hash of an encrypted file
	if err = errors.Join(err, body.Close(), f.Close()); err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// fileName makes a safe file name from the name the sender chose.
func fileName(m *Media) string {
	name := OneLine(m.Name)
	name = name[strings.LastIndexAny(name, `/\`)+1:]
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"|?*`, r) {
			return '_'
		}
		if unicode.Is(unicode.Cf, r) {
			return -1 // Such as the marks that make "gnp.exe" read "exe.png"
		}
		return r
	}, name))
	name = strings.TrimLeft(name, ".-") // Neither hidden nor an option for a command
	ext := filepath.Ext(name)
	if len(ext) > 20 {
		ext = ""
	}
	stem := strings.TrimSuffix(name, ext)
	for len(stem) > 150 {
		_, size := utf8.DecodeLastRuneInString(stem)
		stem = stem[:len(stem)-size]
	}
	if ext == "" {
		if ext = openable[m.Mime]; ext == "" {
			if exts, _ := mime.ExtensionsByType(m.Mime); len(exts) > 0 {
				ext = exts[0]
			}
		}
	}
	return cmp.Or(stem, m.Type, "file") + ext
}

// Types that are safe to open: other programs only show or play them. The
// type comes from the content, the name the sender chose may lie.
var openable = map[string]string{
	"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp", "image/bmp": ".bmp",
	"image/avif": ".avif", "image/heic": ".heic",
	"video/mp4": ".mp4", "video/webm": ".webm", "video/avi": ".avi",
	"audio/mpeg": ".mp3", "audio/wave": ".wav", "audio/aiff": ".aiff", "application/ogg": ".ogg",
	"application/pdf": ".pdf", "text/plain": ".txt",
}

// OpenMedia downloads an attachment to a temporary place, to show it in
// another program.
func (c *Client) OpenMedia(ctx context.Context, m *Media) (string, error) {
	dir, err := openedDir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	tmp, err := c.downloadTo(ctx, m, dir)
	if err != nil {
		return "", err
	}
	kind, err := sniff(tmp)
	ext := openable[kind]
	if err == nil && ext == "" {
		err = errors.New("this type of file is not opened directly: save it instead")
	}
	if err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	name := fileName(m)
	path, err := moveToFree(tmp, dir, strings.TrimSuffix(name, filepath.Ext(name))+ext)
	if err != nil {
		_ = os.Remove(tmp)
	}
	return path, err
}

// sniff finds the type of a file from its first bytes.
func sniff(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	head := make([]byte, 512)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return "", err
	}
	head = head[:n]
	if bytes.HasPrefix(head, []byte("fLaC")) {
		return "audio/mpeg", nil // Players look at the content too
	}
	if len(head) > 1 && head[0] == 0xFF && slices.Contains([]byte{0xFB, 0xFA, 0xF3, 0xF2}, head[1]) {
		return "audio/mpeg", nil // MP3 without tags
	}
	if len(head) > 12 && string(head[4:8]) == "ftyp" {
		switch brand := string(head[8:12]); brand {
		case "avif", "avis":
			return "image/avif", nil
		case "heic", "heix", "mif1":
			return "image/heic", nil
		}
		return "video/mp4", nil // M4A and QuickTime are the same container
	}
	kind, _, _ := mime.ParseMediaType(http.DetectContentType(head))
	return kind, nil
}

// --- UPLOAD ---

// Upload sends a file, with the text of the draft as its caption. It shows
// at once as a local echo.
// ponytail: the whole file is in memory while it uploads; stream it if
// servers with limits in the gigabytes turn up.
func (c *Client) Upload(ctx context.Context, roomID, path string, d Draft) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a file", path)
	}
	name := filepath.Base(path)
	if err := c.checkUpload(ctx, roomID, name, info.Size()); err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return c.sendFile(ctx, roomID, name, data, d)
}

// UploadData is Upload for a file that is only in memory. It may change data.
func (c *Client) UploadData(ctx context.Context, roomID, name string, data []byte, d Draft) error {
	if err := c.checkUpload(ctx, roomID, name, int64(len(data))); err != nil {
		return err
	}
	return c.sendFile(ctx, roomID, name, data, d)
}

// SetAvatar uploads a picture and makes it the own profile picture. It is not
// encrypted: a profile picture is public.
func (c *Client) SetAvatar(ctx context.Context, path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	name := filepath.Base(path)
	if err := c.checkSize(ctx, name, info.Size()); err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	content := fileContent(name, data)
	if content.MsgType != event.MsgImage {
		return fmt.Errorf("%s is not a picture", name)
	}
	resp, err := c.cli.UploadMedia(ctx, mautrix.ReqUploadMedia{ContentBytes: data, ContentType: content.Info.MimeType, Client: mediaHTTP})
	if err != nil {
		return fmt.Errorf("upload: %w", err)
	}
	return c.cli.SetAvatarURL(ctx, resp.ContentURI)
}

// checkUpload refuses a file that the server or the room would not take.
func (c *Client) checkUpload(ctx context.Context, roomID, name string, size int64) error {
	if err := c.checkSize(ctx, name, size); err != nil {
		return err
	}
	_, err := c.sendRequest(id.RoomID(roomID), "")
	return err // Set when encryption is not ready
}

// checkSize refuses a file that the server would not take.
func (c *Client) checkSize(ctx context.Context, name string, size int64) error {
	if size == 0 {
		return fmt.Errorf("%s is empty", name)
	}
	limit := int64(maxUploadBytes)
	if conf, err := c.cli.GetMediaConfig(ctx); err == nil && conf.UploadSize > 0 {
		limit = conf.UploadSize
	}
	if size > limit {
		return fmt.Errorf("%s is too large: the server accepts files up to %.1f MB", name, float64(limit)/(1<<20))
	}
	return nil
}

func (c *Client) sendFile(ctx context.Context, roomID, name string, data []byte, d Draft) error {
	rid := id.RoomID(roomID)
	txn := c.cli.TxnID()
	encrypted := c.isEncrypted(rid)
	content := fileContent(name, data)
	if d.Text != "" {
		caption := c.renderDraft(rid, d)
		content.Body, content.Format, content.FormattedBody = caption.Body, caption.Format, caption.FormattedBody
		if caption.Mentions != nil {
			content.Mentions = caption.Mentions
		}
	}
	c.relate(rid, content, d)
	msg := Message{ID: txn, Sender: c.cli.UserID.String(), Time: time.Now(), ReplyTo: d.ReplyTo, ThreadRoot: d.Thread, Pending: true}
	fillContent(&msg, content)
	c.echo(rid, msg)

	eventID, err := c.uploadAndSend(ctx, rid, content, data, encrypted, txn)
	c.confirmUpload(rid, txn, eventID, content)
	return err
}

func (c *Client) isEncrypted(roomID id.RoomID) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.rooms[roomID]
	return r != nil && r.Encrypted
}

func (c *Client) uploadAndSend(ctx context.Context, roomID id.RoomID, content *event.MessageEventContent, data []byte, encrypted bool, txn string) (string, error) {
	up := mautrix.ReqUploadMedia{ContentBytes: data, ContentType: content.Info.MimeType, FileName: content.FileName, Client: mediaHTTP}
	var file *attachment.EncryptedFile
	if encrypted {
		file = attachment.NewEncryptedFile()
		file.EncryptInPlace(data)
		up.ContentType, up.FileName = "application/octet-stream", "" // Not even the name is for the server
	}
	resp, err := c.cli.UploadMedia(ctx, up)
	if err != nil {
		return "", fmt.Errorf("upload: %w", err)
	}
	if file != nil {
		content.File = &event.EncryptedFileInfo{EncryptedFile: *file, URL: resp.ContentURI.CUString()}
	} else {
		if c.isEncrypted(roomID) {
			return "", errors.New("the room became encrypted during the upload: send the file again")
		}
		content.URL = resp.ContentURI.CUString()
	}
	req, err := c.sendRequest(roomID, txn)
	if err != nil {
		return "", err
	}
	sent, err := c.cli.SendMessageEvent(ctx, roomID, event.EventMessage, content, req)
	if err != nil {
		return "", err
	}
	return sent.EventID.String(), nil
}

// confirmUpload is confirmEcho for a file: the echo also gets its address.
func (c *Client) confirmUpload(roomID id.RoomID, txn, eventID string, content *event.MessageEventContent) {
	c.mu.Lock()
	if r, ok := c.rooms[roomID]; ok && eventID != "" {
		if echo := r.find(txn); echo != nil {
			fillContent(echo, content)
		}
	}
	c.mu.Unlock()
	c.confirmEcho(roomID, txn, eventID)
}

// fileContent describes a file to send.
func fileContent(name string, data []byte) *event.MessageEventContent {
	kind := mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))
	if kind == "" {
		kind = http.DetectContentType(data)
	}
	kind, _, _ = strings.Cut(kind, ";")
	content := &event.MessageEventContent{
		MsgType: event.MsgFile, Body: name, FileName: name,
		Info:     &event.FileInfo{MimeType: kind, Size: len(data)},
		Mentions: &event.Mentions{},
	}
	switch major, _, _ := strings.Cut(kind, "/"); major {
	case "image":
		conf, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			log.Printf("[MEDIA] Size of %s picture: %v", kind, err)
			break // Such as SVG: other clients refuse to show it as a picture
		}
		content.MsgType = event.MsgImage
		content.Info.Width, content.Info.Height = conf.Width, conf.Height
	case "video":
		content.MsgType = event.MsgVideo
	case "audio":
		content.MsgType = event.MsgAudio
	}
	return content
}
