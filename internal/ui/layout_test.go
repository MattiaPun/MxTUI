package ui

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/MattiaPun/MxTUI/internal/config"
	"github.com/MattiaPun/MxTUI/internal/matrix"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
)

// fills checks that a view covers the terminal exactly, borders included.
func fills(t *testing.T, name string, m model) {
	t.Helper()
	lines := strings.Split(m.render(), "\n")
	if len(lines) != m.height {
		t.Errorf("%s at %dx%d: %d lines", name, m.width, m.height, len(lines))
	}
	for i, l := range lines {
		if w := ansi.StringWidth(l); w != m.width {
			t.Errorf("%s at %dx%d: line %d is %d cells wide: %q", name, m.width, m.height, i, w, ansi.Strip(l))
			return
		}
	}
}

func resize(m model, w, h int) model { return feed(m, tea.WindowSizeMsg{Width: w, Height: h}) }

func TestMainViewFillsTerminal(t *testing.T) {
	long := strings.Repeat("wide 日本 text ", 40)
	rooms := []matrix.Room{
		{ID: "!a", Name: long, Topic: long + "\n" + long, Encrypted: true, Typing: []string{long, long}, Unread: 12345},
		{ID: "!s", Name: long, Space: true}, {ID: "!f", Name: "fav", Favourite: true, Highlight: 3},
	}
	var msgs []matrix.Message
	for i := range 30 {
		msgs = append(msgs, matrix.Message{ID: fmt.Sprint("$", i), Sender: fmt.Sprint("@u", i%3, ":x"), SenderName: long,
			Body: long, ReplyTo: "$0", SeenBy: []string{long}, Edited: true, Shield: matrix.ShieldUnverified,
			ThreadCount: i % 2, Time: time.Date(2026, 1, 1+i/10, 0, 0, 0, 0, time.UTC),
			Reactions: []matrix.Reaction{{Key: "👍", Events: map[string]string{"$r": "@bob:x"}}}})
	}
	for _, w := range []int{minWidth, 51, 80, 99, 100, 139, 140, 141, 200} {
		for _, h := range []int{minHeight, 31, 60} {
			base := resize(feed(testModel(t), matrix.UpdateMsg{Mode: matrix.ModeSliding, Rooms: rooms}), w, h)
			fills(t, "no room", base)
			if strings.Contains(ansi.Strip(base.timelineContent()), "…") {
				t.Errorf("hint cut at %dx%d", w, h)
			}
			m := feed(base, matrix.SecurityMsg{Ready: true, CrossSigning: true})
			m, _ = press(t, m, "esc")
			m.openRoom, m.timeline, m.status = "!a", msgs, long
			fills(t, "timeline", m)

			m.replyTo = "$1"
			m, _ = press(t, m, "tab", "tab")
			m.composer.SetValue(long)
			fills(t, "composer", feed(m, nil))

			m.threadRoot = "$0"
			m.setPane(true)
			m.timeline = msgs
			fills(t, "thread", feed(m, nil))

			results := searchResults{}
			for range 40 {
				results.hits = append(results.hits, matrix.Hit{RoomName: long, Msg: matrix.Message{SenderName: long, Body: long}})
			}
			m, _ = update(t, base, "/", long)
			for _, s := range []searchState{
				{mode: searchMessages}, {mode: searchPeople, query: "x", loading: true}, {mode: searchDirectory, query: "x"},
				{mode: searchMessages, query: "x", err: long, idx: 39, searchResults: results},
			} {
				m.search = s
				fills(t, "search", m)
			}

			for name, open := range map[string]func(*model){
				"help":   func(m *model) { m.showHelp = true },
				"logout": func(m *model) { m.confirmLogout = true },
				"delete": func(m *model) { m.confirmDelete = "$0" },
				"react":  func(m *model) { m.reacting = true },
				"notify": func(m *model) { m.rs.open(ropNotify, "!a") },
			} {
				p := base
				open(&p)
				fills(t, name, p)
				if view := ansi.Strip(p.render()); !strings.Contains(view, "[esc]") && !strings.Contains(view, "[n] Cancel") {
					t.Errorf("%s at %dx%d does not show how to close it", name, w, h)
				}
			}
		}
	}
}

func TestComposerGrowsWithWrappedText(t *testing.T) {
	m := roomWithTimeline(t, bobMsg)
	m, _ = update(t, m, "i", strings.Repeat("word ", 40))
	if h := m.composer.Height(); h < 2 || h > composerMaxRows {
		t.Errorf("a line that wraps takes %d rows", h)
	}
	fills(t, "grown", m)
	m, _ = update(t, m, strings.Repeat("word ", 400))
	if h := m.composer.Height(); h != composerMaxRows {
		t.Errorf("%d rows, want the limit", h)
	}
	fills(t, "full", m)
	m.composer.Reset()
	if m = feed(m, nil); m.composer.Height() != 1 {
		t.Errorf("%d rows when empty", m.composer.Height())
	}
}

func TestPaste(t *testing.T) {
	m := roomWithTimeline(t, bobMsg)
	// Nothing to type into: a paste must not act as keys
	m = feed(m, tea.PasteMsg{Content: "d"})
	if m.confirmDelete != "" {
		t.Fatal("a paste ran a key binding")
	}
	m, _ = update(t, m, "i")
	m = feed(m, tea.PasteMsg{Content: "one\ntwo"})
	if m.composer.Value() != "one\ntwo" || m.focus != focusComposer {
		t.Errorf("composer: %q", m.composer.Value())
	}
	m, _ = update(t, m, "esc", "esc", "/")
	if m = feed(m, tea.PasteMsg{Content: "bee"}); len(m.roomList()) != 1 {
		t.Errorf("filter: %q", m.filter.Value())
	}
	m, _ = update(t, m, "enter")
	m.confirmLogout = true
	if m = feed(m, tea.PasteMsg{Content: "y"}); !m.confirmLogout {
		t.Error("a paste answered a question")
	}
}

func TestHelpScrolls(t *testing.T) {
	m := resize(testModel(t), minWidth, minHeight)
	m, _ = press(t, m, "?")
	if view := ansi.Strip(m.render()); !strings.Contains(view, "Cycle focus next") || strings.Contains(view, "Logout") {
		t.Fatal("help should start at the top and not fit")
	}
	for range 200 {
		if m, _ = press(t, m, "j"); strings.Contains(ansi.Strip(m.helpPopup()), "  …") {
			t.Fatal("the hints need a second line and cut the text")
		}
	}
	if !strings.Contains(ansi.Strip(m.render()), "Logout") {
		t.Error("the last key is out of reach")
	}
}

func TestHelpShowsConfiguredKeys(t *testing.T) {
	m := resize(testModel(t), minWidth, minHeight)
	kb := &config.AppConfig.Keybinds
	kb.Global.Back = []string{"ctrl+shift+backspace"}
	kb.Navigation.Up, kb.Navigation.Down = []string{"ctrl+shift+up"}, []string{"ctrl+shift+down"}
	m.showHelp = true
	fills(t, "long keys", m)
	view := ansi.Strip(m.helpPopup())
	for _, want := range []string{"[ctrl+shift+backspace] Close", "[ctrl+shift+up/ctrl+shift+down] Scroll"} {
		if !strings.Contains(view, want) {
			t.Errorf("no %q", want)
		}
	}
	if strings.Contains(view, "  …") {
		t.Error("the hints cut the text")
	}
	kb.Global.Back, kb.Navigation.Up = nil, nil
	if view = ansi.Strip(m.helpPopup()); !strings.Contains(view, "[q] Close") || strings.Contains(view, "Scroll") {
		t.Error("shows keys that are not set")
	}
}

func TestShiftEnterAddsLine(t *testing.T) {
	m := roomWithTimeline(t, bobMsg)
	m, _ = update(t, m, "i", "a")
	m = feed(m, tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift})
	if m, _ = update(t, m, "b"); m.composer.Value() != "a\nb" {
		t.Errorf("%q", m.composer.Value())
	}
}

// Color 7, the default of bubbles, does not show on a light background.
func TestInputsUseTerminalColor(t *testing.T) {
	m := resize(testModel(t), 100, 30)
	m.e2ee.open(popupRecovery, "Key: ", "", true)
	views := map[string]string{"filter": m.filter.View(), "popup": m.e2ee.input.View(), "login": loginView(m), "composer": m.composer.View()}
	for name, view := range views {
		if strings.Contains(view, "\x1b[37m") || strings.Contains(view, ";37m") {
			t.Errorf("%s: %q", name, view)
		}
	}
}

func TestTooSmall(t *testing.T) {
	m := testModel(t)
	for _, size := range [][2]int{{49, 40}, {80, 23}, {10, 3}, {1, 1}} {
		if view := resize(m, size[0], size[1]).render(); size[0] > 30 && !strings.Contains(view, "too small") {
			t.Errorf("%v: %q", size, view)
		}
	}
	if m.width = 0; m.render() != "" {
		t.Error("draws before the size is known")
	}
}

// lipgloss knows no alpha: '#6B6B6BFF' from older configs must keep its color.
func TestColorWithAlpha(t *testing.T) {
	if parseColor("#6B6B6BFF") != parseColor("#6B6B6B") {
		t.Error("alpha dropped the color")
	}
}

func TestPopupKeepsSizeWhileTyping(t *testing.T) {
	m := resize(spaceModel(t), 100, 30)
	for _, key := range []string{"D", "J"} {
		p, _ := press(t, m, key)
		before := lipgloss.Width(p.activePopup())
		p, _ = press(t, p, "@", "b", "o", "b", ":", "example.org and more")
		if after := lipgloss.Width(p.activePopup()); after != before {
			t.Errorf("%s: %d cells, then %d", key, before, after)
		}
	}
	m.reacting = true
	m.reactInput.Focus()
	before := lipgloss.Width(m.activePopup())
	m, _ = press(t, m, "x", "a long text that fills the line of the input and then some more")
	if after := lipgloss.Width(m.activePopup()); after != before {
		t.Errorf("react: %d cells, then %d", before, after)
	}
}

// Without mode 2027 the renderer and the terminal count code points: both
// ways to count must agree on every line, or the border moves.
func TestSplitEmoji(t *testing.T) {
	line := specialStyle.Render("skin 👍🏽 family 👨‍👩‍👧 heart ❤️ flag 🇮🇹 日本 é") + " │"
	got := splitEmoji(line)
	if ansi.StringWidthWc(got) != ansi.StringWidth(line) || ansi.StringWidth(got) != ansi.StringWidth(line) {
		t.Errorf("%d and %d cells, want %d: %q", ansi.StringWidthWc(got), ansi.StringWidth(got), ansi.StringWidth(line), got)
	}
	if text := ansi.Strip(got); !strings.Contains(text, "👍 family 👨 heart") || !strings.Contains(text, "🇮🇹 日本 é │") {
		t.Errorf("%q", text)
	}
}

// A picture goes from the timeline to the terminal, and not over a popup.
func TestPictureReachesTerminal(t *testing.T) {
	trueColor(t)
	media := matrix.Message{ID: "$pic", Sender: "@bob:example.org", SenderName: "Bob", Kind: matrix.KindMedia,
		Media: &matrix.Media{Type: "image", Name: "a.png", URL: "mxc://x/y", Width: 800, Height: 500}}
	m := roomWithTimeline(t, media)
	w, h := m.art.size(media.Media, m.timelineWidth()-len(indent))
	loaded(m.art, "mxc://x/y", w, h)
	m.atStart["!a"] = true // The client does not have this room: a page of history empties it
	fills(t, "picture", m)
	view := m.View()
	if len(view.Images) != 1 || view.Images[0].Clip.Dx() != w || view.Images[0].Clip.Dy() != h || strings.ContainsFunc(view.Content, isMarker) {
		t.Fatalf("images: %+v", view.Images)
	}

	for protocol, want := range map[tea.ImageProtocol]string{tea.ImageProtocolKitty: "\x1b_G", tea.ImageProtocolSixel: "\x1bP"} {
		// Without the size of a cell the pictures reload, so size them like that
		m := m
		m.art = newArtStore()
		m.art.setSupport(tea.ImageSupportMsg{Protocol: protocol, CellWidth: 10, CellHeight: 20})
		clear(m.bodies)
		w, h := m.art.size(media.Media, m.timelineWidth()-len(indent))
		loaded(m.art, "mxc://x/y", w, h)
		var out bytes.Buffer
		p := tea.NewProgram(m, tea.WithInput(nil), tea.WithOutput(&out), tea.WithWindowSize(m.width, m.height),
			tea.WithColorProfile(colorprofile.TrueColor), tea.WithImageProtocol(protocol))
		go func() {
			time.Sleep(200 * time.Millisecond) // A few frames
			p.Quit()
		}()
		final, err := p.Run()
		if err != nil {
			t.Fatal(err)
		}
		Close(final) // Init started the sync: the next run starts it again
		if !strings.Contains(out.String(), want) {
			t.Errorf("%v: no picture in the output", protocol)
		}
	}

	m.showHelp = true
	fills(t, "picture under a popup", m)
	if len(m.View().Images) != 0 {
		t.Error("a picture covers the popup")
	}
}
