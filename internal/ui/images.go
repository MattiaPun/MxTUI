package ui

import (
	"context"
	"fmt"
	"image"
	"log"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"git.punjwani.pm/Mattia/MxTUI/internal/config"
	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
	"golang.org/x/image/draw"
)

// Pictures are drawn with half blocks: every cell shows two pixels, one above
// the other, as the text and background color of a ▀.

const (
	maxArtWidth  = 40 // Cells
	maxArtHeight = 12
	maxArtLoads  = 4   // At the same time
	maxArtKept   = 400 // Pictures in memory
	artTimeout   = time.Minute
)

type artKey struct {
	url  string
	w, h int // Cells the picture has to fit into
}

// art is a picture as terminal lines. No lines and not loading: it failed.
type art struct {
	lines   []string
	loading bool
}

// artStore holds the drawn pictures. Only Update writes to it, and View runs
// on the same goroutine.
type artStore struct {
	art     map[artKey]art
	loading int
	version int // Grows with every change, for the caches built on it
}

func newArtStore() *artStore { return &artStore{art: make(map[artKey]art)} }

// retry forgets the pictures that failed to load.
func (s *artStore) retry() {
	for key, a := range s.art {
		if len(a.lines) == 0 && !a.loading {
			delete(s.art, key)
		}
	}
}

type artMsg struct {
	store *artStore // The one that asked: another account may be logged in now
	key   artKey
	lines []string
}

type artWant struct {
	key   artKey
	media *matrix.Media // Nil for an avatar
}

// hasColor is false until the terminal reports what it can show: pictures are
// nothing but colors.
var hasColor bool

func imagesOn() bool {
	return config.AppConfig.Theme.DisplayImages && hasColor
}

func avatarsOn() bool {
	return config.AppConfig.Theme.DisplayAvatars && hasColor
}

func loadArtCmd(client *matrix.Client, store *artStore, want artWant) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), artTimeout)
		defer cancel()
		var img image.Image
		var err error
		if want.media != nil {
			img, err = client.Preview(ctx, want.media)
		} else {
			img, err = client.Avatar(ctx, want.key.url)
		}
		msg := artMsg{store: store, key: want.key}
		if err != nil {
			log.Printf("[MEDIA] Preview: %v", err)
			return msg
		}
		if kittyOn() {
			transmit, lines, err := kittyImage(img, want.key.w, want.key.h, want.media == nil)
			if err != nil {
				log.Printf("[MEDIA] kitty: %v", err)
				return msg
			}
			if _, err := os.Stdout.Write(transmit); err != nil {
				log.Printf("[MEDIA] kitty: %v", err)
				return msg
			}
			msg.lines = lines
			return msg
		}
		msg.lines = drawImage(img, want.key.w, want.key.h, want.media == nil)
		return msg
	}
}

func (s *artStore) done(msg artMsg) {
	s.loading--
	s.version++
	s.art[msg.key] = art{lines: msg.lines}
}

// loadArt starts loading the pictures that are on the screen.
func (m *model) loadArt() tea.Cmd {
	if m.client == nil || m.viewMode != viewMain || m.width < minWidth || m.height < minHeight {
		return nil
	}
	if m.art.loading >= maxArtLoads || !imagesOn() && !avatarsOn() {
		return nil
	}
	if len(m.art.art) > maxArtKept && m.art.loading == 0 {
		clear(m.art.art) // The disk cache still has them
		m.art.version++
	}
	var cmds []tea.Cmd
	for _, want := range m.wantedArt() {
		if _, ok := m.art.art[want.key]; ok || want.key.url == "" {
			continue
		}
		if m.art.loading >= maxArtLoads {
			break // The next result comes back here
		}
		m.art.art[want.key] = art{loading: true}
		m.art.loading++
		cmds = append(cmds, loadArtCmd(m.client, m.art, want))
	}
	return tea.Batch(cmds...)
}

// wantedArt lists the pictures on the screen, newest message first.
func (m model) wantedArt() []artWant {
	var out []artWant
	avatar := func(url string, w, h int) {
		if avatarsOn() {
			out = append(out, artWant{key: artKey{url, w, h}})
		}
	}
	if m.rs.info != nil {
		if room := m.roomByID(m.rs.info.room); room != nil {
			avatar(room.Avatar, infoAvatarW, infoAvatarH)
		}
		return out
	}
	if m.openRoom == "" {
		return nil
	}
	if m.composerAvatar() {
		avatar(m.client.MyAvatar(m.openRoom), avatarW, avatarH)
	}
	panes := []model{m}
	if m.threadRoot != "" && m.layout().threadW > 0 {
		other := m
		other.swapPane()
		panes = append(panes, other)
	}
	for _, p := range panes {
		_, owner := p.timelineRows()
		start, end := p.visibleRange(len(owner))
		last := -1
		for i := end - 1; i >= start; i-- {
			if owner[i] < 0 || owner[i] == last {
				continue
			}
			last = owner[i]
			msg := &p.timeline[last]
			avatar(msg.Avatar, avatarW, avatarH)
			if msg.Kind == matrix.KindMedia && msg.Media != nil && imagesOn() && msg.Media.HasPreview() && !msg.ThreadNote {
				w, h := artSize(msg.Media, p.timelineWidth()-len(indent))
				out = append(out, artWant{key: artKey{msg.Media.URL, w, h}, media: msg.Media})
			}
		}
	}
	return out
}

// artSize is the box for a picture in cells: its own size when that is known
// and fits, else the largest one with its shape.
func artSize(media *matrix.Media, width int) (int, int) {
	return fit(media.Width, media.Height, clamp(width, 1, maxArtWidth), maxArtHeight)
}

// fit scales a picture down into a box of cells, and never up.
func fit(imgW, imgH, maxW, maxH int) (int, int) {
	if imgW <= 0 || imgH <= 0 {
		return maxW, maxH
	}
	scale := min(1, float64(maxW)/float64(imgW), float64(2*maxH)/float64(imgH))
	return clamp(int(float64(imgW)*scale+0.5), 1, maxW), clamp(int(float64(imgH)*scale/2+0.5), 1, maxH)
}

// middle is the largest part of a picture, around its middle, with the shape
// of a w by h box.
func middle(src image.Rectangle, w, h int) image.Rectangle {
	cutW, cutH := src.Dx(), src.Dx()*h/w
	if cutH > src.Dy() {
		cutW, cutH = src.Dy()*w/h, src.Dy()
	}
	cutW, cutH = max(cutW, 1), max(cutH, 1)
	x, y := src.Min.X+(src.Dx()-cutW)/2, src.Min.Y+(src.Dy()-cutH)/2
	return image.Rect(x, y, x+cutW, y+cutH)
}

// drawImage scales a picture into at most w by h cells. cover fills all of
// them and cuts off what sticks out.
func drawImage(img image.Image, w, h int, cover bool) []string {
	src := img.Bounds()
	if src.Empty() {
		return nil
	}
	if cover {
		src = middle(src, w, 2*h)
	} else {
		w, h = fit(src.Dx(), src.Dy(), w, h)
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, 2*h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, src, draw.Src, nil)

	pixel := func(x, y int) string {
		c := dst.NRGBAAt(x, y)
		if c.A < 128 {
			return "" // The terminal background shows through
		}
		return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
	}
	lines := make([]string, h)
	for row := range lines {
		var line strings.Builder
		for x := 0; x < w; {
			top, bottom := pixel(x, 2*row), pixel(x, 2*row+1)
			n := 1
			for x+n < w && pixel(x+n, 2*row) == top && pixel(x+n, 2*row+1) == bottom {
				n++
			}
			x += n
			style, char := lipgloss.NewStyle(), "▀"
			switch {
			case top == "" && bottom == "":
				line.WriteString(strings.Repeat(" ", n))
				continue
			case top == "":
				style, char = style.Foreground(lipgloss.Color(bottom)), "▄"
			case bottom == "":
				style = style.Foreground(lipgloss.Color(top))
			default:
				style = style.Foreground(lipgloss.Color(top)).Background(lipgloss.Color(bottom))
			}
			line.WriteString(style.Render(strings.Repeat(char, n)))
		}
		lines[row] = line.String()
	}
	return lines
}

// avatarLines draws an avatar, or blocks in the color of the user until it
// is there.
func (m model) avatarLines(url, userID string) []string {
	if avatarsOn() {
		if a := m.art.art[artKey{url, avatarW, avatarH}]; len(a.lines) == avatarH {
			return a.lines
		}
	}
	block := nickStyle(userID).Render(strings.Repeat("▓", avatarW))
	return []string{block, block}
}
