package ui

import (
	"context"
	"errors"
	"image"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"git.punjwani.pm/Mattia/MxTUI/internal/config"
	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/image/draw"
)

// Bubble Tea draws the pictures over the text, as sharp as the terminal can:
// with kitty graphics, Sixel or iTerm2 images, or else with half blocks. The
// text keeps the space free, and every line of a picture starts with a marker.
// So pictures scroll and clip like text, and View finds them on the screen.

const (
	maxArtWidth  = 40 // Cells
	maxArtHeight = 12
	maxArtLoads  = 4   // At the same time
	maxArtKept   = 128 // Pictures in memory
	maxAvatar    = 256 // Pixels, each way
	artTimeout   = time.Minute
)

// Markers are private characters that format.Clean drops from the text of
// others. Each one stands for a line of a picture.
const (
	markerBase = 0x100000
	markerRows = 16 // At least the lines of the tallest picture
)

func isMarker(r rune) bool { return r >= markerBase }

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
	pics    []tea.Image // The loaded ones, in the order of their markers
	cell    image.Point // Pixels of a picture that take one cell at its own size
	px      image.Point // Pixels of a cell on the screen
	loading int
	version int // Grows with every change, for the caches built on it
}

func newArtStore() *artStore {
	return &artStore{art: make(map[artKey]art), cell: image.Pt(1, 2), px: image.Pt(10, 20)}
}

func (s *artStore) clear() {
	clear(s.art) // The disk cache still has them
	s.pics = nil
	s.version++
}

// setSupport takes in how the terminal draws. A half block shows two pixels
// per cell, so small pictures need more cells then.
func (s *artStore) setSupport(msg tea.ImageSupportMsg) {
	px := image.Pt(max(msg.CellWidth, 1), max(msg.CellHeight, 1))
	cell := px
	if msg.Protocol == tea.ImageProtocolHalfBlocks {
		cell = image.Pt(1, 2)
	}
	if cell != s.cell || px != s.px {
		s.cell, s.px = cell, px
		s.clear()
	}
}

// place finds the markers on the screen. It returns the screen without them,
// and the pictures with the part of each one that shows.
func (s *artStore) place(screen string) (string, []tea.Image) {
	if strings.IndexFunc(screen, isMarker) < 0 {
		return screen, nil
	}
	type spot struct{ pic, x, y int }
	seen := make(map[spot]int)
	var out []tea.Image
	lines := strings.Split(screen, "\n")
	for y, line := range lines {
		for {
			i := strings.IndexFunc(line, isMarker)
			if i < 0 {
				break
			}
			r, size := utf8.DecodeRuneInString(line[i:])
			x := ansi.StringWidth(line[:i])
			line = line[:i] + " " + line[i+size:]
			pic, row := int(r-markerBase)/markerRows, int(r-markerBase)%markerRows
			if pic >= len(s.pics) {
				continue
			}
			at := spot{pic, x, y - row}
			n, ok := seen[at]
			if !ok {
				img := s.pics[pic]
				img.X, img.Y, img.Clip = x, y-row, &image.Rectangle{}
				n = len(out)
				seen[at], out = n, append(out, img)
			}
			*out[n].Clip = out[n].Clip.Union(image.Rect(x, y, x+out[n].Width, y+1))
		}
		lines[y] = line
	}
	return strings.Join(lines, "\n"), out
}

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
	pic   tea.Image // Without a picture it failed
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
	cell, px := store.cell, store.px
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
		if err == nil && img.Bounds().Empty() {
			err = errors.New("empty picture")
		}
		if err != nil {
			log.Printf("[MEDIA] Preview: %v", err)
			return msg
		}
		w, h := want.key.w, want.key.h
		if want.media == nil {
			msg.pic = tea.Image{Image: shrink(img, maxAvatar, maxAvatar), Width: w, Height: h, Fit: tea.FitCover}
			return msg
		}
		if want.media.Width <= 0 || want.media.Height <= 0 { // The box was a guess
			w, h = fit(img.Bounds().Dx(), img.Bounds().Dy(), w, h, cell)
		}
		msg.pic = tea.Image{Image: shrink(img, w*px.X, h*px.Y), Width: w, Height: h}
		return msg
	}
}

func (s *artStore) done(msg artMsg) {
	s.loading--
	s.version++
	var lines []string
	if msg.pic.Image != nil {
		for row := range msg.pic.Height {
			marker := string(rune(markerBase + len(s.pics)*markerRows + row))
			lines = append(lines, marker+strings.Repeat(" ", msg.pic.Width-1))
		}
		s.pics = append(s.pics, msg.pic)
	}
	s.art[msg.key] = art{lines: lines}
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
		m.art.clear()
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
				w, h := m.art.size(msg.Media, p.timelineWidth()-len(indent))
				out = append(out, artWant{key: artKey{msg.Media.URL, w, h}, media: msg.Media})
			}
		}
	}
	return out
}

// size is the box for a picture in cells: its own size when that is known
// and fits, else the largest one with its shape.
func (s *artStore) size(media *matrix.Media, width int) (int, int) {
	return fit(media.Width, media.Height, clamp(width, 1, maxArtWidth), maxArtHeight, s.cell)
}

// fit scales a picture down into a box of cells, and never up.
func fit(imgW, imgH, maxW, maxH int, cell image.Point) (int, int) {
	if imgW <= 0 || imgH <= 0 {
		return maxW, maxH
	}
	w, h := float64(imgW)/float64(cell.X), float64(imgH)/float64(cell.Y)
	scale := min(1, float64(maxW)/w, float64(maxH)/h)
	return clamp(int(w*scale+0.5), 1, maxW), clamp(int(h*scale+0.5), 1, maxH)
}

// shrink scales a picture down to at most w by h pixels, to save memory.
func shrink(img image.Image, w, h int) image.Image {
	b := img.Bounds()
	scale := min(float64(w)/float64(b.Dx()), float64(h)/float64(b.Dy()))
	if scale >= 1 {
		return img
	}
	dst := image.NewNRGBA(image.Rect(0, 0, max(int(float64(b.Dx())*scale), 1), max(int(float64(b.Dy())*scale), 1)))
	draw.CatmullRom.Scale(dst, dst.Rect, img, b, draw.Src, nil)
	return dst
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
