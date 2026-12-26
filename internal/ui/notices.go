package ui

import (
	"context"
	"fmt"
	"os"
	"slices"

	tea "charm.land/bubbletea/v2"
	"git.punjwani.pm/Mattia/MxTUI/internal/config"
	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
	"github.com/charmbracelet/x/ansi"
)

// Notifications, their level per room, unread navigation and the own presence.

const (
	maxNotifications = 3 // Per sync batch, a summary stands for the rest
	noticeLength     = 200
)

// noticeCmd shows what the push rules ask for, unless the user looks at that
// room right now.
func (m model) noticeCmd(notices []matrix.Notice) tea.Cmd {
	if m.quiet {
		return nil
	}
	notices = slices.DeleteFunc(slices.Clone(notices), func(n matrix.Notice) bool {
		return !m.blurred && n.RoomID == m.openRoom
	})
	if len(notices) == 0 {
		return nil
	}
	shown := min(len(notices), maxNotifications)
	var cmds []tea.Cmd
	for _, n := range notices[:shown] {
		if cmd := notifyCmd(m.noticeText(n)); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	if rest := len(notices) - shown; rest > 0 {
		if cmd := notifyCmd(notification{title: "MxTUI", body: plural(rest, "more message")}); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	return tea.Batch(tea.Sequence(cmds...), bellCmd())
}

// noticeText puts the room in the title and the sender above the message. In
// a direct chat the title is the sender.
func (m model) noticeText(n matrix.Notice) notification {
	out := notification{
		title: matrix.OneLine(n.Msg.SenderName),
		body:  ansi.Truncate(matrix.OneLine(preview(&n.Msg)), noticeLength, "…"),
	}
	if !n.Direct && n.RoomName != "" && n.RoomName != out.title {
		out.title, out.sender = n.RoomName, out.title
	}
	avatar := n.Msg.Avatar
	if room := m.roomByID(n.RoomID); avatar == "" && room != nil {
		avatar = room.Avatar
	}
	out.icon = avatarIcon(m.client, avatar)
	send := m.send
	out.click = func() { send(openNoticeMsg{room: n.RoomID, thread: n.Msg.ThreadRoot}) }
	return out
}

// openNoticeMsg is a click on a notification.
type openNoticeMsg struct{ room, thread string }

// openNotice goes to the chat of a notification. Popups close: most are about
// the room that was open.
func (m *model) openNotice(msg openNoticeMsg) tea.Cmd {
	if m.client == nil || m.viewMode != viewMain {
		return nil // Logged out since
	}
	m.stopJump()
	m.leaveSearch()
	m.confirmDelete, m.reacting, m.showHelp, m.confirmLogout = "", false, false, false
	m.rs.popup, m.rs.info = ropNone, nil

	room := m.roomByID(msg.room)
	switch {
	case room == nil:
		m.status = "this room is no longer in your list"
		return nil
	case room.Invite:
		m.rs.open(ropInvite, room.ID)
		return nil
	}
	show := m.goToRoom(*room)
	return tea.Batch(show, m.openThread(msg.thread))
}

func bellCmd() tea.Cmd {
	if !config.AppConfig.App.TerminalBell {
		return nil
	}
	return func() tea.Msg {
		_, _ = os.Stdout.WriteString("\a")
		return nil
	}
}

// globalKeys handles the keys of this file. ok is false for others.
func (m model) globalKeys(key string) (tea.Model, tea.Cmd, bool) {
	kb := config.AppConfig.Keybinds
	switch {
	case keyMatches(key, kb.Rooms.NextUnread):
		return m, m.nextRoom("unread rooms", matrix.Room.HasUnread), true
	case keyMatches(key, kb.Rooms.NextHighlight):
		return m, m.nextRoom("mentions", func(r matrix.Room) bool { return r.Highlight > 0 }), true
	case keyMatches(key, kb.Other.ToggleNotifications):
		m.quiet = !m.quiet
		switch {
		case m.quiet:
			m.status = "notifications off until you quit"
		case !config.AppConfig.App.Notifications && !config.AppConfig.App.TerminalBell:
			m.status = "notifications are off in the config"
		default:
			m.status = "notifications on"
		}
		return m, nil, true
	case keyMatches(key, kb.Other.TogglePresence):
		states := matrix.PresenceStates
		client := m.client
		next := states[(slices.Index(states, client.OwnPresence())+1)%len(states)]
		name := map[string]string{"online": "online", "unavailable": "away", "offline": "offline"}[next]
		return m, action("others see you as "+name, func(ctx context.Context) error { return client.SetPresence(ctx, next) }), true
	}
	return m, nil, false
}

// nextRoom opens the next room that matches, below the open one and around.
// It looks through all rooms, and leaves the space if it has to.
func (m *model) nextRoom(what string, match func(matrix.Room) bool) tea.Cmd {
	home := *m
	home.rs.space = ""
	home.filter.Reset()
	rooms := home.roomList() // The order on screen
	at := slices.IndexFunc(rooms, func(r matrix.Room) bool { return r.ID == m.openRoom })
	for i := range rooms {
		r := rooms[(at+1+i)%len(rooms)]
		if r.ID == m.openRoom || r.Invite || !match(r) {
			continue
		}
		if m.roomQuery() != "" {
			m.closeSearch()
		}
		if !m.inSpace(r) {
			m.selectSpace("")
		}
		m.selectRoom(r.ID)
		m.fixRoomsOffset()
		return m.showRoom(r)
	}
	m.status = "no " + what
	return nil
}

// notifyLevels are the rows of the notifications popup.
var notifyLevels = []string{"", matrix.NotifyAll, matrix.NotifyMentions, matrix.NotifyMuted}

func notifyName(level string) string {
	if level == "" {
		return "account default"
	}
	return level
}

func (m *model) notifyKeys(key string) tea.Cmd {
	s := &m.rs
	nav := config.AppConfig.Keybinds.Navigation
	switch {
	case keyMatches(key, nav.Up):
		s.idx = max(s.idx-1, 0)
	case keyMatches(key, nav.Down):
		s.idx = min(s.idx+1, len(notifyLevels)-1)
	case keyMatches(key, nav.Select):
		client, room, level := m.client, s.room, notifyLevels[s.idx]
		s.busy, s.err = true, ""
		return memberCmd(fmt.Sprintf("notifications: %s", notifyName(level)),
			func(ctx context.Context) error { return client.SetNotify(ctx, room, level) })
	}
	return nil
}
