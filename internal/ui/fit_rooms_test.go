package ui

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"git.punjwani.pm/Mattia/MxTUI/internal/config"
	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
	"github.com/charmbracelet/x/ansi"
)

var fitSizes = [][2]int{{minWidth, minHeight}, {80, 24}, {140, 40}}

// shows checks that a view fills the terminal and has all the texts.
func shows(t *testing.T, name string, m model, want ...string) {
	t.Helper()
	fills(t, name, m)
	view := ansi.Strip(m.render())
	for _, text := range want {
		if !strings.Contains(view, text) {
			t.Errorf("%s at %dx%d lacks %q:\n%s", name, m.width, m.height, text, view)
		}
	}
}

func TestRoomPopupsFit(t *testing.T) {
	long := strings.Repeat("long 日本 ", 60)
	var results []matrix.PublicRoom
	for range 30 {
		results = append(results, matrix.PublicRoom{ID: "!p", Name: long, Topic: long, Space: true})
	}
	for _, size := range fitSizes {
		base := resize(feed(testModel(t), matrix.UpdateMsg{Mode: matrix.ModeSliding, Rooms: []matrix.Room{
			{ID: "!r", Name: long, Topic: long}, {ID: "!i", Name: long, Invite: true, Inviter: "@" + long},
		}}), size[0], size[1])
		for _, tt := range []struct {
			name string
			open func(m *model)
			want []string
		}{
			{"invite", func(m *model) { m.rs.open(ropInvite, "!i") }, []string{"[y] Join", "[n] Decline", "[esc] Later"}},
			{"leave", func(m *model) { m.rs.open(ropLeave, "!r") }, []string{"[y] Leave", "[f] Leave and forget", "[n] Cancel"}},
			{"join", func(m *model) { m.rs.askJoin("#"+long, nil) }, []string{"[y] Join", "[n] Cancel"}},
			{"links", func(m *model) {
				m.rs.open(ropLinks, "!r")
				for range 60 {
					m.rs.links = append(m.rs.links, "https://example.org/"+long)
				}
				m.rs.idx = 50
			}, []string{"> https://example.org", "[enter] Open", "[esc] Cancel"}},
			{"create", func(m *model) {
				*m, _ = press(t, *m, "C")
				m.rs.create.Public, m.rs.create.Parent, m.rs.room = true, "!r", "!r"
			}, []string{"Encrypted", "[enter] Create", "[esc] Cancel"}},
			{"directory", func(m *model) {
				*m, _ = press(t, *m, "J")
				*m = feed(*m, directoryMsg{rooms: results})
				m.rs.idx = 20
			}, []string{"> long", "[up/down] Select", "[esc] Close"}},
			{"directory of another server", func(m *model) {
				*m, _ = press(t, *m, "J")
				m.rs.searched, m.rs.loading = "server:matrix.org rust", false
			}, []string{"Public rooms on matrix.org", "[esc] Close"}},
			{"role", func(m *model) {
				m.rs.info = &infoState{room: "!r", info: matrix.RoomInfo{MyPower: 100}}
				m.rs.askRole(*m.rs.info, matrix.Member{ID: "@" + long, Power: 0})
				m.rs.idx = 2
			}, []string{"> admin", "moderator", "member", "This is your own level", "[enter] Set", "[esc] Cancel"}},
			{"pinned", func(m *model) {
				m.rs.open(ropPinned, "!r")
				for range 60 {
					m.rs.pinned = append(m.rs.pinned, matrix.Message{ID: "$p", Sender: "@bob:x", SenderName: long, Body: long})
				}
				m.rs.idx = 40
			}, []string{"> ", "[enter] Go to", "[p] Unpin", "[esc] Close"}},
			{"kick", func(m *model) { m.rs.ask(promptKick, "!r", "@"+long) }, []string{"[enter] Confirm", "[esc] Cancel"}},
			{"report", func(m *model) { m.rs.ask(promptReport, "!r", "$1") }, []string{"Report message", "[enter] Confirm", "[esc] Cancel"}},
			{"delete reason", func(m *model) { m.rs.ask(promptDelete, "!r", "$1") }, []string{"Delete message", "[enter] Confirm", "[esc] Cancel"}},
			{"upload", func(m *model) { m.rs.ask(promptUpload, "!r", "") }, []string{"[tab] Complete", "[enter] Next"}},
			{"caption", func(m *model) { m.askCaption(outgoing{name: long, to: place{room: "!r"}}) }, []string{"Send long", "[enter] Send", "[esc] Cancel"}},
		} {
			m := base
			tt.open(&m)
			m = feed(m, tea.PasteMsg{Content: long})
			shows(t, tt.name, m, tt.want...)
			m.rs.err = "failed " + long
			shows(t, tt.name+" error", m, append(tt.want, "failed long")...)
		}
	}
}

type fakeBrowser struct{ url, code string }

func (b fakeBrowser) URL() string                                  { return b.url }
func (b fakeBrowser) Code() string                                 { return b.code }
func (b fakeBrowser) Wait(context.Context) (config.Account, error) { return config.Account{}, nil }

func TestLoginFits(t *testing.T) {
	long := strings.Repeat("日本 went wrong ", 40)
	for _, size := range fitSizes {
		base := testModel(t)
		base.viewMode = viewLogin
		base = resize(base, size[0], size[1])
		for method := range loginTypeCount {
			m := base
			m.loginType = method
			m = feed(m, tea.PasteMsg{Content: long})
			shows(t, "login", m, "Login method", "[tab] Next field", "[enter] Log in")
			m.loginErr, m.loading = long, true
			shows(t, "login error", m, "went wrong", "Connecting...", "[enter] Log in")
		}
		m := base
		m.browser = fakeBrowser{"https://example.org/device?q=" + strings.Repeat("Z", 100), "ABCD-EFGH"}
		shows(t, "browser", m, "ABCD-EFGH", "[esc] Cancel")
		if n := strings.Count(ansi.Strip(m.render()), "Z"); n != 100 {
			t.Errorf("address cut at %v: %d of 100", size, n)
		}
		m.browser = fakeBrowser{"https://example.org/" + strings.Repeat("Z", 5000), "ABCD-EFGH"}
		shows(t, "browser long", m, "ABCD-EFGH", "[esc] Cancel")
	}
}

func TestPasteReachesPopupsAndLogin(t *testing.T) {
	paste := tea.PasteMsg{Content: "y q"}
	m, _ := press(t, spaceModel(t), "C")
	if m = feed(m, paste); m.rs.form[rowName].Value() != "y q" {
		t.Errorf("create: %q", m.rs.form[rowName].Value())
	}
	m, _ = press(t, spaceModel(t), "J")
	if m = feed(m, paste); m.rs.input.Value() != "y q" {
		t.Errorf("directory: %q", m.rs.input.Value())
	}
	m = spaceModel(t)
	m.viewMode = viewLogin
	m.loginInputs[inputUser].SetValue("")
	if m = feed(m, paste); m.loginInputs[inputUser].Value() != "y q" {
		t.Errorf("login: %q", m.loginInputs[inputUser].Value())
	}
}
