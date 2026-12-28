package ui

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// composing is a model with text typed into the composer.
func composing(t *testing.T, keys ...string) model {
	t.Helper()
	m, _ := press(t, roomWithTimeline(t, bobMsg), append([]string{"i"}, keys...)...)
	return m
}

// Times and emoticons must be sent, not replaced.
func TestEmojiListStaysClosed(t *testing.T) {
	for _, typed := range []string{":30", ":DD", ":00", ":oo", ":10", ":-)", "at 10:30", "`:smile"} {
		m := composing(t, typed)
		if got := m.suggestions(); got != nil {
			t.Errorf("%q: %v", typed, got)
			continue
		}
		if m, cmd := press(t, m, "enter"); cmd == nil || m.composer.Value() != "" {
			t.Errorf("%q is not sent", typed)
		}
	}
	for query, want := range map[string]string{"100": "100", "thumbs": "thumbsup"} {
		if got := matchEmoji(query); !slices.Contains(got, want) {
			t.Errorf("%q: %v", query, got)
		}
	}
}

func TestEmojiInsertAroundColons(t *testing.T) {
	smile := emojiShortcodes["smile"]
	for after, want := range map[string]string{
		":":      smile,
		": x":    smile + " x",
		":wave:": smile + ":wave:",
		" hello": smile + " hello",
		"\nnext": smile + "\nnext",
	} {
		m := composing(t)
		m.setText(":smile", after)
		m.insertEmoji("smile")
		if got := m.composer.Value(); got != want {
			t.Errorf("before %q: %q", after, got)
		}
	}
}

func TestEmojiDismissalIsForOneName(t *testing.T) {
	m := composing(t, ":sm", "esc")
	// Pasted in one go: no key press saw the text in between
	if m, _ = press(t, m, " :ta"); m.suggestions() == nil {
		t.Errorf("no list for the next name in %q", m.composer.Value())
	}
}

func TestEmojiList(t *testing.T) {
	m := composing(t, ":sm")
	list := m.suggestions()
	last := len(list) - 1
	if m, _ = press(t, m, "up"); m.emojiPick != last {
		t.Errorf("up from the first: %d", m.emojiPick)
	}
	if m, _ = press(t, m, "down"); m.emojiPick != 0 {
		t.Errorf("down from the last: %d", m.emojiPick)
	}

	// On a second line
	m = composing(t, "one")
	m.composer.InsertString("\n")
	m, _ = press(t, m, ":sm", "enter")
	if want := "one\n" + emojiShortcodes[list[0]]; m.composer.Value() != want {
		t.Errorf("second line: %q", m.composer.Value())
	}

	// Between backticks is code, after them it is not
	if m = composing(t, "`a` :sm"); m.suggestions() == nil {
		t.Error("no list after code")
	}

	// Another room starts without the dismissal, at the same place
	m = composing(t, ":sm", "esc", "esc")
	m, _ = press(t, m, "esc", "j", "enter", "i", ":sm")
	if m.openRoom != "!b" || m.suggestions() == nil {
		t.Errorf("room %q: %v", m.openRoom, m.suggestions())
	}
}

func TestEmojiInThread(t *testing.T) {
	for _, width := range []int{160, 80} {
		m := threadModel(t, width)
		var next tea.Model = m
		for _, k := range []string{"enter", "i", ":sm"} {
			next, _ = next.(model).Update(key(k))
		}
		m = next.(model)
		list := m.suggestions()
		if !m.inThread || list == nil || !strings.Contains(ansi.Strip(m.render()), ":"+list[0]+":") {
			t.Fatalf("width %d: thread %v list %v", width, m.inThread, list)
		}
		fills(t, "thread", m)
		if m, _ = press(t, m, "enter"); m.composer.Value() != emojiShortcodes[list[0]] || m.activeThread() != "$root" {
			t.Errorf("width %d: %q", width, m.composer.Value())
		}
	}
}

func TestUseEmoji(t *testing.T) {
	recent := slices.Clone(defaultEmoji)
	got := useEmoji(recent, "🆕")
	if len(got) != len(defaultEmoji) || got[0] != "🆕" || got[1] != defaultEmoji[0] {
		t.Errorf("new one: %v", got)
	}
	if got = useEmoji(got, defaultEmoji[2]); len(got) != len(defaultEmoji) || got[0] != defaultEmoji[2] || got[1] != "🆕" {
		t.Errorf("known one: %v", got)
	}
	if !slices.Equal(recent, defaultEmoji) {
		t.Error("changed the list it was given")
	}
}

func TestAvatarFailure(t *testing.T) {
	m := roomWithTimeline(t, bobMsg)
	msg := avatarCmd(m.client, t.TempDir()+"/none.png")().(actionResultMsg)
	if msg.err == nil || msg.status != "" {
		t.Fatalf("%+v", msg)
	}
	if m = feed(m, msg); !strings.HasPrefix(m.status, "avatar: ") {
		t.Errorf("status %q", m.status)
	}
}
