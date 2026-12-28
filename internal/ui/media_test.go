package ui

import (
	"bytes"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/MattiaPun/MxTUI/internal/config"
	"github.com/MattiaPun/MxTUI/internal/matrix"
	"github.com/charmbracelet/x/ansi"
)

func trueColor(t *testing.T) {
	t.Helper()
	old := hasColor
	hasColor = true
	t.Cleanup(func() { hasColor = old })
}

// loaded gives the store a finished picture and returns its lines.
func loaded(s *artStore, url string, w, h int) []string {
	key := artKey{url, w, h}
	s.done(artMsg{store: s, key: key, pic: tea.Image{Image: image.NewNRGBA(image.Rect(0, 0, w, h)), Width: w, Height: h}})
	return s.art[key].lines
}

func TestPlaceImages(t *testing.T) {
	s := newArtStore()
	a, b := loaded(s, "a", 5, 3), loaded(s, "b", 2, 2)
	if len(a) != 3 || ansi.StringWidth(a[0]) != 5 {
		t.Fatalf("%d lines of %d cells", len(a), ansi.StringWidth(a[0]))
	}
	// The first line of a is scrolled out, b shows twice on the same rows
	screen, images := s.place("日本 " + a[1] + "|" + b[0] + b[0] + "\n\x1b[31m日本\x1b[m " + a[2] + "|" + b[1] + b[1])
	if want := "日本      |    \n\x1b[31m日本\x1b[m      |    "; screen != want {
		t.Errorf("screen %q", screen)
	}
	if len(images) != 3 {
		t.Fatalf("%d images", len(images))
	}
	for i, want := range []struct {
		x, y int
		clip image.Rectangle
	}{{5, -1, image.Rect(5, 0, 10, 2)}, {11, 0, image.Rect(11, 0, 13, 2)}, {13, 0, image.Rect(13, 0, 15, 2)}} {
		if im := images[i]; im.X != want.x || im.Y != want.y || *im.Clip != want.clip {
			t.Errorf("image %d at %d,%d clip %v", i, im.X, im.Y, *im.Clip)
		}
	}
	s.clear()
	if screen, images = s.place(a[0]); len(images) != 0 || strings.TrimSpace(screen) != "" {
		t.Error("a marker of a dropped picture stays")
	}
}

func TestImageSupport(t *testing.T) {
	m := roomWithTimeline(t, bobMsg)
	loaded(m.art, "a", 5, 3)
	media := &matrix.Media{Width: 200, Height: 100}
	if w, h := m.art.size(media, 80); w != 40 || h != 10 {
		t.Errorf("half blocks: %dx%d", w, h)
	}
	m = feed(m, tea.ImageSupportMsg{Protocol: tea.ImageProtocolSixel, CellWidth: 10, CellHeight: 20})
	if w, h := m.art.size(media, 80); w != 20 || h != 5 || len(m.art.pics) != 0 {
		t.Errorf("sixel: %dx%d, %d old pictures", w, h, len(m.art.pics))
	}
}

func TestShrink(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 1000, 10))
	if got := shrink(img, 100, 100).Bounds(); got.Dx() != 100 || got.Dy() != 1 {
		t.Errorf("%v", got)
	}
	if shrink(img, 1000, 10) != image.Image(img) {
		t.Error("a picture that fits was copied")
	}
}

func TestFit(t *testing.T) {
	for _, c := range [][6]int{
		{800, 500, 40, 12, 38, 12}, {16, 16, 40, 12, 16, 8}, {0, 0, 40, 12, 40, 12},
		{10000, 1, 40, 12, 40, 1}, {1, 10000, 40, 12, 1, 12},
	} {
		if w, h := fit(c[0], c[1], c[2], c[3], image.Pt(1, 2)); w != c[4] || h != c[5] {
			t.Errorf("fit(%v) = %d, %d", c, w, h)
		}
	}
}

// A picture of unknown size arrives above the screen: the text stays put.
func TestArtKeepsScrollPosition(t *testing.T) {
	trueColor(t)
	media := matrix.Message{ID: "$pic", Sender: "@bob:example.org", Kind: matrix.KindMedia, Media: &matrix.Media{Type: "image", Name: "a.png", URL: "mxc://x/y"}}
	msgs := []matrix.Message{media}
	for i := range 60 {
		msgs = append(msgs, matrix.Message{ID: "$" + string(rune('A'+i)), Sender: "@bob:example.org", SenderName: "Bob", Body: "line " + string(rune('A'+i))})
	}
	m := roomWithTimeline(t, msgs...)
	m, _ = update(t, m, "g", "g")
	m.scroll -= 5
	before := strings.Split(m.timelineContent(), "\n")
	w, h := m.art.size(media.Media, m.timelineWidth()-len(indent))
	key := artKey{"mxc://x/y", w, h}
	if !m.art.art[key].loading {
		t.Fatal("the visible picture does not load")
	}
	m, _ = sendMsg(t, m, artMsg{store: m.art, key: key, pic: tea.Image{Image: image.NewNRGBA(image.Rect(0, 0, 9, 9)), Width: 9, Height: h - 2}})
	after := strings.Split(m.timelineContent(), "\n")
	if got, want := after[len(after)-1], before[len(before)-1]; got != want {
		t.Errorf("bottom line moved from %q to %q", want, got)
	}
	// A picture for a session that ended changes nothing
	version := m.art.version
	m, _ = sendMsg(t, m, artMsg{store: newArtStore(), key: key})
	if m.art.version != version {
		t.Error("a result of another store was taken")
	}
}

func TestMediaLabel(t *testing.T) {
	got := mediaLabel(&matrix.Media{Type: "video", Name: "a.mp4", Size: 1_500_000, Width: 640, Height: 480, Duration: 3725 * time.Second})
	if got != "[video] a.mp4 · 1.5 MB · 640x480 · 1:02:05" {
		t.Error(got)
	}
	for n, want := range map[int64]string{999: "999 B", 1000: "1.0 kB", 999_999: "1.0 MB", 45_000: "45 kB", 5e12: "5000 GB"} {
		if got := sizeText(n); got != want {
			t.Errorf("sizeText(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestPaths(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	for _, name := range []string{"report one.pdf", "report two.pdf", ".hidden", "äb", "äc"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{
		"~/r": "~/report ", "~/s": "~/sub/", "~/nope": "~/nope", "~/ä": "~/ä", "": "", dir + "/report o": dir + "/report one.pdf",
	} {
		if got := completePath(in); got != want {
			t.Errorf("completePath(%q) = %q, want %q", in, got, want)
		}
	}
	file := filepath.Join(dir, "report one.pdf")
	for _, in := range []string{file, " " + file + " ", "'" + file + "'", `"~/report one.pdf"`, strings.ReplaceAll(file, " ", `\ `), "file://" + strings.ReplaceAll(file, " ", "%20")} {
		if got := cleanPath(in); got != file {
			t.Errorf("cleanPath(%q) = %q", in, got)
		}
	}
}

func TestUploadPrompt(t *testing.T) {
	m := roomWithTimeline(t, bobMsg)
	m, _ = update(t, m, "u", "/no/such/file", "enter")
	if m.rs.popup != ropPrompt || !strings.Contains(m.rs.err, "no such file") {
		t.Fatalf("popup=%d err=%q, want the prompt to stay with an error", m.rs.popup, m.rs.err)
	}
	file := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(file, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	m.rs.input.SetValue(file)
	m, _ = update(t, m, "enter")
	if m.rs.popup != ropPrompt || m.rs.prompt != promptCaption {
		t.Fatalf("popup=%d prompt=%d, want the caption", m.rs.popup, m.rs.prompt)
	}
	if left, _ := update(t, m, "esc"); left.rs.popup != ropNone || left.status != "" {
		t.Errorf("esc: popup=%d status=%q", left.rs.popup, left.status)
	}
	gone := m
	gone.openRoom = "!b"
	if gone, cmd := update(t, gone, "enter"); cmd != nil || !strings.Contains(gone.status, "not sent") {
		t.Errorf("sent from a closed room: %q", gone.status)
	}
	m, cmd := update(t, m, "look", "enter")
	if m.rs.popup != ropNone || cmd == nil || !strings.Contains(m.status, "a.txt") {
		t.Errorf("popup=%d status=%q, want an upload", m.rs.popup, m.status)
	}
	// It failed: the caption is not lost
	m = feed(m, actionResultMsg{err: errTest, to: place{room: "!a"}, unsent: &draft{text: "look"}})
	wantDraft(t, m, "look", "", "")
	m.nextDraft()
	// /avatar reads the path as /upload does
	m.client = nil // The command must not run here
	t.Setenv("HOME", t.TempDir())
	if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), "me.png"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, cmd, errText := m.runCommand("avatar", "~/me.png"); cmd == nil || errText != "" {
		t.Errorf("/avatar: %q", errText)
	}
	if _, cmd, errText := m.runCommand("avatar", "~/nope.png"); cmd != nil || errText == "" {
		t.Error("/avatar with a missing file")
	}
	// A typo in /upload keeps the text
	m, _ = update(t, m, "i", "/upload /nope", "enter")
	if m.composer.Value() != "/upload /nope" {
		t.Errorf("composer=%q", m.composer.Value())
	}
}

func TestPasteImage(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("fakes wl-paste")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	alt := tea.KeyPressMsg{Code: 'v', Mod: tea.ModAlt}
	paste := func(m model) model {
		t.Helper()
		next, cmd := m.Update(alt)
		if cmd == nil {
			t.Fatal("alt+v does nothing")
		}
		return feed(next.(model), cmd())
	}
	base := roomWithTimeline(t, bobMsg)
	base.atStart["!a"] = true
	if m := paste(base); !strings.Contains(m.status, "wl-paste") {
		t.Errorf("no tool: %q", m.status)
	}
	tool := func(script string) {
		if err := os.WriteFile(filepath.Join(dir, "wl-paste"), []byte("#!/bin/sh\n"+script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	tool("echo 'No suitable type' >&2; exit 1\n")
	if m := paste(base); !strings.Contains(m.status, "no picture") || m.rs.popup != ropNone {
		t.Errorf("no picture: %q", m.status)
	}
	tool(`printf '\211PNG\r\n\032\nrest'`)
	inComposer, _ := update(t, base, "i", "text")
	for _, m := range []model{base, inComposer} {
		m = paste(m)
		if m.rs.prompt != promptCaption || !strings.HasPrefix(m.rs.file.name, "image-") || !bytes.HasSuffix(m.rs.file.data, []byte("rest")) {
			t.Fatalf("prompt=%d file=%+v status=%q", m.rs.prompt, m.rs.file, m.status)
		}
		draft := m.composer.Value()
		m, cmd := update(t, m, "enter")
		if cmd == nil || m.rs.popup != ropNone || m.rs.file.data != nil || m.composer.Value() != draft {
			t.Errorf("popup=%d composer=%q, want an upload and the draft", m.rs.popup, m.composer.Value())
		}
	}
	// Late: the user is in another room
	next, cmd := base.Update(alt)
	m := next.(model)
	m.openRoom = "!b"
	if m = feed(m, cmd()); m.rs.popup != ropNone {
		t.Error("a late picture opened a prompt in another room")
	}
	if got := decodeAppleData([]byte("«data PNGf89504E47»\n")); string(got) != "\x89PNG" {
		t.Errorf("osascript: %q", got)
	}
}

// --- THREADS ---

func threadModel(t *testing.T, width int) model {
	t.Helper()
	root := matrix.Message{ID: "$root", Sender: "@bob:example.org", SenderName: "Bob", Body: "topic", ThreadCount: 2, ThreadLast: &matrix.Message{SenderName: "Al", Body: "last"}}
	note := matrix.Message{ID: "$reply", Sender: "@al:example.org", SenderName: "Al", Body: "last", ThreadRoot: "$root", ThreadNote: true}
	m := roomWithTimeline(t, root, myMsg, note)
	next, _ := m.Update(tea.WindowSizeMsg{Width: width, Height: 40})
	return next.(model)
}

func TestThreadPanes(t *testing.T) {
	m := threadModel(t, 160)
	if !strings.Contains(ansi.Strip(m.render()), "↳ 2 replies in thread · Al: last") {
		t.Error("no summary under the root")
	}
	m, cmd := update(t, m, "enter") // On the note
	if m.threadRoot != "$root" || !m.inThread || cmd == nil {
		t.Fatalf("root=%q inThread=%v", m.threadRoot, m.inThread)
	}
	m.timeline = []matrix.Message{{ID: "$root", Body: "topic"}, {ID: "$reply", Body: "last", ThreadRoot: "$root"}}
	if view := ansi.Strip(m.render()); !strings.Contains(view, "THREAD") || !strings.Contains(view, "hello") {
		t.Error("wide terminals show the room and the thread")
	}

	// Tab goes composer, then the room; writing there leaves the thread
	m, _ = update(t, m, "i")
	if m.activeThread() != "$root" || m.composerTitle() != "IN THREAD" {
		t.Errorf("thread=%q title=%q", m.activeThread(), m.composerTitle())
	}
	m, _ = update(t, m, "shift+tab")
	if m.focus != focusTimeline || m.inThread || m.activeThread() != "" {
		t.Errorf("focus=%d inThread=%v, want the room", m.focus, m.inThread)
	}
	if len(m.timeline) != 3 || len(m.other.timeline) != 2 {
		t.Errorf("panes mixed up: %d and %d messages", len(m.timeline), len(m.other.timeline))
	}

	// Too narrow for both: the thread takes over
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	m = next.(model)
	if !m.inThread || strings.Contains(ansi.Strip(m.render()), "hello") {
		t.Error("a narrow terminal still shows the room")
	}
	m, _ = update(t, m, "esc")
	if m.threadRoot != "" || m.inThread || len(m.timeline) != 3 || m.focus != focusTimeline {
		t.Error("esc does not go back to the room")
	}
}

func TestDeletedRootOpensThread(t *testing.T) {
	m := roomWithTimeline(t, matrix.Message{ID: "$root", Kind: matrix.KindRedacted, ThreadCount: 1})
	if m, _ = update(t, m, "t"); m.threadRoot != "$root" {
		t.Error("the replies to a deleted message are out of reach")
	}
}

func TestResizeKeepsTextOnScreen(t *testing.T) {
	m := roomWithTimeline(t, bobMsg, myMsg)
	m.scroll = 500
	next, _ := m.Update(tea.WindowSizeMsg{Width: 200, Height: 60})
	if !strings.Contains(ansi.Strip(next.(model).render()), "hello") {
		t.Error("scrolled past the text")
	}
}

func TestThreadReloadsAfterGap(t *testing.T) {
	m, _ := update(t, threadModel(t, 160), "enter")
	reloads := func(gaps map[string]bool) bool {
		_, cmd := m.Update(matrix.UpdateMsg{Rooms: m.rooms, Gaps: gaps})
		return slices.ContainsFunc(results(cmd), func(msg tea.Msg) bool { _, ok := msg.(threadMsg); return ok })
	}
	m.atStart["!a"] = true
	if !reloads(map[string]bool{"!a": true}) {
		t.Error("the open thread keeps its hole")
	}
	if m.atStart["!a"] {
		t.Error("the history before the gap does not load")
	}
	if reloads(map[string]bool{"!b": true}) {
		t.Error("a gap in another room loads the thread")
	}
}

// results runs a command and the ones it batches.
func results(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		return []tea.Msg{msg}
	}
	var out []tea.Msg
	for _, c := range batch {
		out = append(out, results(c)...)
	}
	return out
}

func TestThreadClosesWithRoom(t *testing.T) {
	m := threadModel(t, 160)
	m, _ = update(t, m, "enter")
	next, _ := m.Update(matrix.UpdateMsg{Rooms: []matrix.Room{{ID: "!b", Name: "bees"}}})
	m = next.(model)
	if m.openRoom != "" || m.threadRoot != "" || m.inThread {
		t.Errorf("open=%q thread=%q", m.openRoom, m.threadRoot)
	}
	// The answer to a load that ended late
	m, _ = sendMsg(t, m, threadMsg{room: "!a", root: "$root", err: errTest})
	if m.status != "" {
		t.Errorf("status=%q", m.status)
	}
}

func TestDaysAndSpoilers(t *testing.T) {
	day := time.Date(2026, 3, 1, 23, 59, 0, 0, time.Local)
	m := roomWithTimeline(t,
		matrix.Message{ID: "$1", Sender: "@bob:example.org", SenderName: "Bob", Body: "late", Time: day},
		matrix.Message{ID: "$2", Sender: "@bob:example.org", SenderName: "Bob", Body: "x", HTML: "a <span data-mx-spoiler>secret</span>", Time: day.Add(2 * time.Minute)})
	view := ansi.Strip(m.render())
	if !strings.Contains(view, "Sun, 1 Mar 2026") || !strings.Contains(view, "Mon, 2 Mar 2026") || strings.Count(view, "Bob ") != 2 {
		t.Error("a new day needs a line and a new header")
	}
	reveal := func(m model) bool { return m.revealed["$2"] }
	m, _ = update(t, m, "enter")
	if !reveal(m) {
		t.Error("enter does not reveal the spoiler")
	}
	config.AppConfig.App.DateFormat = ""
	if strings.Contains(ansi.Strip(m.render()), "2026") {
		t.Error("an empty date format hides the line")
	}
}

func TestViewFitsWithThread(t *testing.T) {
	trueColor(t)
	for _, size := range [][2]int{{50, 25}, {90, 30}, {139, 40}, {140, 40}, {200, 60}} {
		m := threadModel(t, 160)
		m, _ = update(t, m, "enter")
		next, _ := m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		m = next.(model)
		lines := strings.Split(m.render(), "\n")
		if len(lines) != size[1] {
			t.Errorf("%v: %d lines", size, len(lines))
		}
		for _, l := range lines {
			if lipgloss.Width(l) != size[0] {
				t.Errorf("%v: a line of %d cells: %q", size, lipgloss.Width(l), ansi.Strip(l))
				break
			}
		}
	}
}
