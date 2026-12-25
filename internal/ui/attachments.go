package ui

import (
	"context"
	"errors"
	"fmt"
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

func uploadCmd(client *matrix.Client, room, path string, d matrix.Draft) tea.Cmd {
	return transfer(func(ctx context.Context) (string, error) {
		if err := client.Upload(ctx, room, path, d); err != nil {
			return "", fmt.Errorf("upload: %w", err)
		}
		return "sent " + filepath.Base(path), nil
	})
}

// upload checks a path the user typed and sends the file to the active pane.
func (m *model) upload(input string) (tea.Cmd, error) {
	path := cleanPath(input)
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, fmt.Errorf("no such file: %s", path)
	case err != nil:
		return nil, err
	case !info.Mode().IsRegular():
		return nil, fmt.Errorf("not a file: %s", path)
	case info.Size() == 0:
		return nil, fmt.Errorf("empty file: %s", path)
	}
	draft := matrix.Draft{ReplyTo: m.replyTo, Thread: m.activeThread()}
	m.replyTo = ""
	m.cursorMsg, m.scroll = "", 0
	m.answered()
	m.status = "uploading " + filepath.Base(path) + "..."
	return uploadCmd(m.client, m.openRoom, path, draft), nil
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
