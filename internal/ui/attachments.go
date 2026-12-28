package ui

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/MattiaPun/MxTUI/internal/config"
	"github.com/MattiaPun/MxTUI/internal/matrix"
	"github.com/atotto/clipboard"
)

const transferTimeout = 15 * time.Minute

// transfer runs an upload or download and reports what it returns.
func transfer(fn func(ctx context.Context) (string, error)) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), transferTimeout)
		defer cancel()
		status, err := fn(ctx)
		return actionResultMsg{status: status, err: err}
	}
}

func saveMediaCmd(client *matrix.Client, media *matrix.Media) tea.Cmd {
	return transfer(func(ctx context.Context) (string, error) {
		path, err := client.SaveMedia(ctx, media)
		if err != nil {
			return "", fmt.Errorf("save: %w", err)
		}
		return "saved " + path, nil
	})
}

func openMediaCmd(client *matrix.Client, media *matrix.Media) tea.Cmd {
	return transfer(func(ctx context.Context) (string, error) {
		path, err := client.OpenMedia(ctx, media)
		if err != nil {
			return "", fmt.Errorf("open: %w", err)
		}
		name := "xdg-open"
		if runtime.GOOS == "darwin" {
			name = "open"
		}
		cmd := exec.Command(name, path)
		if err := cmd.Start(); err != nil {
			return "", fmt.Errorf("open: %w", err)
		}
		go func() { _ = cmd.Wait() }()
		return "opened " + filepath.Base(path), nil
	})
}

func avatarCmd(client *matrix.Client, path string) tea.Cmd {
	return transfer(func(ctx context.Context) (string, error) {
		if err := client.SetAvatar(ctx, path); err != nil {
			return "", fmt.Errorf("avatar: %w", err)
		}
		return "profile picture changed", nil
	})
}

// outgoing is a file to send: one on disk, or a pasted picture in data.
type outgoing struct {
	name string
	path string
	data []byte
	to   place // Where the user started it
}

// uploadCmd sends a file. When that fails the caption comes back as a draft.
func uploadCmd(client *matrix.Client, f outgoing, d matrix.Draft) tea.Cmd {
	upload := transfer(func(ctx context.Context) (string, error) {
		var err error
		if f.data != nil {
			err = client.UploadData(ctx, f.to.room, f.name, f.data, d)
		} else {
			err = client.Upload(ctx, f.to.room, f.path, d)
		}
		if err != nil {
			return "", fmt.Errorf("upload: %w", err)
		}
		return "sent " + f.name, nil
	})
	return func() tea.Msg {
		msg := upload().(actionResultMsg)
		if msg.err != nil && d.Text != "" {
			msg.to, msg.unsent = f.to, &draft{text: d.Text, replyTo: d.ReplyTo}
		}
		return msg
	}
}

// pickFile checks a path the user typed.
func (m model) pickFile(input string) (outgoing, error) {
	path := cleanPath(input)
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		err = fmt.Errorf("no such file: %s", path)
	case err != nil:
	case !info.Mode().IsRegular():
		err = fmt.Errorf("not a file: %s", path)
	case info.Size() == 0:
		err = fmt.Errorf("empty file: %s", path)
	}
	return outgoing{name: filepath.Base(path), path: path, to: m.place()}, err
}

// upload sends a file to where it was started. The caption may be empty.
func (m *model) upload(f outgoing, caption string) tea.Cmd {
	if f.to.room != m.openRoom || f.to.thread != "" && f.to.thread != m.threadRoot {
		m.status = f.name + " was not sent: its room or thread closed"
		return nil
	}
	draft := matrix.Draft{Text: caption, Thread: f.to.thread}
	if f.to == m.place() {
		draft.ReplyTo, m.replyTo = m.replyTo, ""
		m.cursorMsg, m.scroll = "", 0
		m.answered()
	}
	m.status = "uploading " + f.name + "..."
	return uploadCmd(m.client, f, draft)
}

// askCaption is the last step before a file goes out.
func (m *model) askCaption(f outgoing) tea.Cmd {
	m.rs.file = f
	return m.rs.ask(promptCaption, f.to.room, "")
}

// --- CLIPBOARD ---

const (
	maxPasteBytes = 100 << 20
	pngMagic      = "\x89PNG\r\n\x1a\n"
)

// pasteMsg brings the picture on the clipboard.
type pasteMsg struct {
	to   place
	data []byte
	err  error
}

func (m model) pasteImageCmd() tea.Cmd {
	to, text := m.place(), m.focus == focusComposer
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		data, err := clipboardImage(ctx)
		if err != nil && text { // No picture: paste the text, as usual
			if s, e := clipboard.ReadAll(); e == nil && s != "" {
				return tea.PasteMsg{Content: s}
			}
		}
		return pasteMsg{to: to, data: data, err: err}
	}
}

func (m *model) handlePaste(msg pasteMsg) tea.Cmd {
	switch {
	case m.client == nil:
		return nil
	case msg.err != nil:
		m.status = "paste: " + msg.err.Error()
		return nil
	case msg.to != m.place() || m.rs.info != nil || m.activePopup() != "":
		m.status = "the picture was not pasted: paste it again"
		return nil // The user went on with something else
	}
	name := "image-" + time.Now().Format("20060102-150405") + ".png"
	return m.askCaption(outgoing{name: name, data: msg.data, to: msg.to})
}

// clipboardImage reads a PNG picture with the clipboard tool of the system.
func clipboardImage(ctx context.Context) ([]byte, error) {
	args := []string{"xclip", "-selection", "clipboard", "-target", "image/png", "-out"}
	if _, err := exec.LookPath("wl-paste"); err == nil && os.Getenv("WAYLAND_DISPLAY") != "" {
		args = []string{"wl-paste", "--no-newline", "--type", "image/png"}
	}
	if runtime.GOOS == "darwin" {
		args = []string{"osascript", "-e", "the clipboard as «class PNGf»"}
	}
	if _, err := exec.LookPath(args[0]); err != nil {
		return nil, errors.New("this needs wl-paste (Wayland) or xclip (X11)")
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	data, _ := io.ReadAll(io.LimitReader(out, maxPasteBytes+1))
	if len(data) > maxPasteBytes {
		cancel()
	}
	err = cmd.Wait()
	if len(data) > maxPasteBytes {
		return nil, errors.New("the picture on the clipboard is too large")
	}
	if runtime.GOOS == "darwin" {
		data = decodeAppleData(data)
	}
	if err != nil || !bytes.HasPrefix(data, []byte(pngMagic)) {
		return nil, errors.New("no picture on the clipboard")
	}
	return data, nil
}

// decodeAppleData reads what osascript prints for a picture: «data PNGf89504E…».
func decodeAppleData(out []byte) []byte {
	text := strings.TrimSpace(string(out))
	text = strings.TrimSuffix(strings.TrimPrefix(text, "«data PNGf"), "»")
	data, _ := hex.DecodeString(text)
	return data
}

// activeThread is the thread the composer writes to, or "".
func (m model) activeThread() string {
	if m.inThread {
		return m.threadRoot
	}
	return ""
}

// cleanPath accepts what terminals insert for a dropped file: quotes,
// escaped spaces and file:// addresses.
func cleanPath(s string) string {
	s = strings.TrimSpace(s)
	if n := len(s); n >= 2 && (s[0] == '\'' || s[0] == '"') && s[n-1] == s[0] {
		return config.ExpandHome(s[1 : n-1])
	}
	if rest, ok := strings.CutPrefix(s, "file://"); ok {
		if path, err := url.PathUnescape(rest); err == nil {
			return path
		}
	}
	if _, err := os.Stat(config.ExpandHome(s)); err != nil && runtime.GOOS != "windows" {
		s = strings.NewReplacer(`\ `, " ", `\(`, "(", `\)`, ")", `\'`, "'", `\&`, "&").Replace(s)
	}
	return config.ExpandHome(s)
}

// completePath extends a path as far as the files on disk allow.
func completePath(input string) string {
	if input == "" {
		return input
	}
	dir, base := filepath.Split(input)
	entries, err := os.ReadDir(config.ExpandHome(filepath.Clean(dir + ".")))
	if err != nil {
		return input
	}
	common, found := "", 0
	isDir := false
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, base) || base == "" && strings.HasPrefix(name, ".") {
			continue
		}
		found++
		if found == 1 {
			info, err := os.Stat(filepath.Join(config.ExpandHome(filepath.Clean(dir+".")), name)) // Follows links
			common, isDir = name, err == nil && info.IsDir()
			continue
		}
		for !strings.HasPrefix(name, common) {
			r := []rune(common)
			common = string(r[:len(r)-1])
		}
	}
	if found == 0 {
		return input
	}
	if found == 1 && isDir {
		common += "/"
	}
	return dir + common
}

// mediaLabel describes an attachment in one line.
func mediaLabel(media *matrix.Media) string {
	parts := []string{"[" + media.Type + "] " + media.Name}
	if media.Size > 0 {
		parts = append(parts, sizeText(media.Size))
	}
	if media.Width > 0 && media.Height > 0 {
		parts = append(parts, fmt.Sprintf("%dx%d", media.Width, media.Height))
	}
	if d := media.Duration.Round(time.Second); d > 0 {
		text := fmt.Sprintf("%d:%02d", int(d.Minutes())%60, int(d.Seconds())%60)
		if d >= time.Hour {
			text = fmt.Sprintf("%d:%02d:%02d", int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60)
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, " · ")
}

func sizeText(n int64) string {
	units := []string{"kB", "MB", "GB"}
	if n < 1000 {
		return fmt.Sprintf("%d B", n)
	}
	f := float64(n) / 1000
	for i, unit := range units {
		if f < 999.5 || i == len(units)-1 {
			if f < 9.95 {
				return fmt.Sprintf("%.1f %s", f, unit)
			}
			return fmt.Sprintf("%.0f %s", f, unit)
		}
		f /= 1000
	}
	return ""
}
