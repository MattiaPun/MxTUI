package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/MattiaPun/MxTUI/internal/config"
	"github.com/MattiaPun/MxTUI/internal/matrix"
	"github.com/charmbracelet/x/ansi"
)

func (m model) View() tea.View {
	screen, images := m.art.place(m.render())
	if !joinsEmoji {
		screen = splitEmoji(screen)
	}
	v := tea.NewView(screen)
	v.Images = images
	v.AltScreen = true
	v.ReportFocus = true
	v.WindowTitle = "MxTUI"
	if config.AppConfig.App.MouseSupport {
		v.MouseMode = tea.MouseModeCellMotion
	}
	return v
}

func (m model) render() string {
	if m.width == 0 {
		return "" // No window size yet
	}
	if m.width < minWidth || m.height < minHeight {
		return viewTooSmallContent(m)
	}
	base := m.BaseView()
	if popup := m.activePopup(); popup != "" {
		return m.overlay(base, popup)
	}
	return base
}

// activePopup renders the popup on top, or "". The order is that of handleKeys.
func (m model) activePopup() string {
	switch {
	case m.viewMode != viewMain:
		return ""
	case m.e2ee.active():
		return m.e2eePopup()
	case m.confirmLogout:
		return m.logoutPopup()
	case m.confirmDelete != "":
		return m.deletePopup()
	case m.reacting:
		return m.reactPopup()
	case m.rs.popup != ropNone:
		return m.roomPopup()
	case m.showHelp:
		return m.helpPopup()
	}
	return ""
}

// layout holds the inner sizes (without borders) of the Draft C columns.
type layout struct {
	rail      bool
	listW     int
	mainW     int
	threadW   int // 0 when there is no thread, or no room for it beside the timeline
	listH     int
	timelineH int // Lines above the composer, in the same box
}

func (m model) layout() layout {
	l := layout{rail: m.width >= railBreakpoint}
	l.listW = max(20, m.width*20/100)
	used := l.listW + 2
	if l.rail {
		used += railWidth + 2
	}
	if m.threadRoot != "" && m.width >= threadBreakpoint {
		l.threadW = m.width/4 - 2
		used += l.threadW + 2
	}
	l.mainW = m.width - used - 2
	l.listH = m.height - 2
	l.timelineH = l.listH - m.composerHeight()
	return l
}

// composerHeight is a blank line and the status line plus the input rows.
func (m model) composerHeight() int { return 2 + m.composer.Height() }

// Content area of the timeline: one cell of padding each side, a cursor
// gutter, header + blank line on top.
func (m model) timelineWidth() int {
	l := m.layout()
	if m.inThread && l.threadW > 0 {
		return max(l.threadW-3, 10)
	}
	return max(l.mainW-3, 10)
}

func (m model) timelineBodyHeight() int {
	l := m.layout()
	if m.inThread && l.threadW > 0 {
		return max(l.listH-2, 1)
	}
	return max(l.timelineH-2, 1)
}

func (m model) roomListHeight() int { return max(m.layout().listH-3, 1) }

// box renders content into a bordered pane of an exact inner size: lipgloss
// counts the borders as part of the size.
func box(style lipgloss.Style, w, h int, content string) string {
	lines := strings.Split(content, "\n")
	if len(lines) > h {
		lines = lines[:h]
	}
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, w-2, "…")
	}
	return style.Padding(0, 1).Width(w + 2).Height(h + 2).Render(strings.Join(lines, "\n"))
}

func (m model) border(focus int) lipgloss.Style {
	if m.focus == focus {
		return activeBorderStyle
	}
	return borderStyle
}

func (m model) BaseView() string {
	if m.viewMode == viewLogin {
		return loginView(m)
	}

	if m.rs.info != nil {
		return box(activeBorderStyle, m.width-2, m.height-2, m.infoContent(m.width-4, m.height-2))
	}

	l := m.layout()
	var cols []string

	if l.rail {
		cols = append(cols, box(m.border(focusRail), railWidth, l.listH, m.railContent(l.listH)))
	}

	cols = append(cols, box(m.border(focusRooms), l.listW, l.listH, m.roomListContent(l.listW-2)))

	room, thread := m, m
	if l.threadW > 0 {
		// Both show: the inactive one is not the active pane of its copy
		behind := &room
		if !m.inThread {
			behind = &thread
		}
		behind.swapPane()
		behind.focus = -1
	}
	style := room.border(focusTimeline)
	if m.focus == focusComposer {
		style = activeBorderStyle
	}
	timeline := lipgloss.NewStyle().Height(l.timelineH).MaxHeight(l.timelineH).Render(room.timelineContent())
	if list := m.suggestionLines(); len(list) > 0 { // Over the newest lines: the layout stays
		lines := strings.Split(timeline, "\n")
		copy(lines[len(lines)-len(list):], list)
		timeline = strings.Join(lines, "\n")
	}
	cols = append(cols, box(style, l.mainW, l.listH, timeline+"\n\n"+m.composerContent()))
	if l.threadW > 0 {
		cols = append(cols, box(thread.border(focusTimeline), l.threadW, l.listH, thread.timelineContent()))
	}

	return lipgloss.JoinHorizontal(lipgloss.Top, cols...)
}

func (m model) roomListContent(width int) string {
	if m.filtering && m.search.mode != searchRooms {
		return m.searchContent(width)
	}
	total, unread := 0, 0
	for _, r := range m.rooms {
		if m.inSpace(r) {
			total++
			if r.HasUnread() {
				unread++
			}
		}
	}
	name := "HOME"
	if space := m.roomByID(m.rs.space); space != nil {
		name = strings.ToUpper(matrix.OneLine(space.Name))
	}
	if !m.layout().rail && len(m.spaces()) > 0 {
		name = "< " + ansi.Truncate(name, max(width-4, 1), "…") + " >" // Stands in for the rail
	}
	if m.filtering {
		name = m.search.title()
	}
	header := lipgloss.NewStyle().Bold(true).Render(name)
	counts := fmt.Sprintf("%s · %d unread", plural(total, "room"), unread)
	if lipgloss.Width(counts) > width {
		counts = fmt.Sprintf("%d unread", unread)
	}
	summary := subtleStyle.Render(counts)
	if m.filtering || m.roomQuery() != "" {
		summary = m.filter.View()
	}
	rooms := m.roomList()

	lines := []string{header, summary, ""}
	if len(rooms) == 0 && m.roomQuery() != "" {
		lines = append(lines, subtleStyle.Render("No matching rooms"))
		return strings.Join(lines, "\n")
	}
	if len(rooms) == 0 {
		empty := "No rooms yet"
		if m.rs.space != "" {
			empty = "No joined rooms: " + join(config.AppConfig.Keybinds.Rooms.JoinRoom) + " lists them"
		}
		if m.syncMode == matrix.ModeConnecting || m.syncMode == matrix.ModeOffline {
			empty = "Loading rooms..."
		}
		lines = append(lines, subtleStyle.Render(empty))
		return strings.Join(lines, "\n")
	}

	height := m.roomListHeight()
	rows := roomRows(rooms)
	for _, i := range rows[min(m.roomsOffset, len(rows)):min(m.roomsOffset+height, len(rows))] {
		if i < 0 {
			lines = append(lines, subtleStyle.Render(sectionNames[-1-i]))
			continue
		}
		lines = append(lines, m.roomLine(rooms[i], i, width))
	}
	return strings.Join(lines, "\n")
}

func (m model) roomLine(r matrix.Room, i, width int) string {
	cursor := "  "
	if i == m.cursorRooms {
		cursor = "> "
	}

	right := ""
	switch {
	case r.Invite:
		right = subtleStyle.Render("invite")
	case r.Highlight > 0:
		right = highlightStyle.Render(fmt.Sprintf("@%d", r.Highlight))
	case r.Unread > 0:
		right = fmt.Sprint(r.Unread)
	case r.Marked:
		right = "•"
	case moved(&r):
		right = subtleStyle.Render("moved")
	case r.Notify == matrix.NotifyMuted:
		right = subtleStyle.Render("muted")
	}

	dot := presenceDot(r.Presence)
	width -= lipgloss.Width(dot)
	nameWidth := width - lipgloss.Width(cursor) - lipgloss.Width(right) - 1
	name := ansi.Truncate(r.Name, max(nameWidth, 1), "…")
	gap := strings.Repeat(" ", max(width-lipgloss.Width(cursor)-lipgloss.Width(name)-lipgloss.Width(right), 1))

	nameStyle := lipgloss.NewStyle()
	if r.HasUnread() {
		nameStyle = nameStyle.Bold(true)
	}
	if r.ID == m.openRoom {
		nameStyle = nameStyle.Foreground(Theme.Special)
	}
	if i == m.cursorRooms {
		if m.focus == focusRooms {
			cursor = cursorFocusedStyle.Render(cursor)
		} else {
			cursor = cursorStyle.Render(cursor)
		}
	}

	return cursor + dot + nameStyle.Render(name) + gap + right
}

// composerAvatar reports whether the own avatar shows left of the input.
func (m model) composerAvatar() bool {
	return avatarsOn() && m.client != nil && m.openRoom != "" && m.layout().mainW >= 50
}

func (m model) composerWidth() int {
	width := m.layout().mainW - 3 // The gutter of the timeline, so both line up
	if m.composerAvatar() {
		width -= avatarW + 1
	}
	return width
}

// composerContent looks like the next message of the chat: the own avatar, a
// line with what the message does and who else is typing, then the input.
func (m model) composerContent() string {
	room := m.openRoomData()
	if room == nil {
		return "\n " + subtleStyle.Render("> select a room")
	}
	width := m.composerWidth()
	m.composer.Placeholder = ansi.Truncate("message "+room.Name, max(width-3, 1), "…") // Or it wraps
	if m.inThread {
		m.composer.Placeholder = "reply in thread"
	}
	if moved(room) {
		hint := "this room moved: " + join(config.AppConfig.Keybinds.Messages.Compose) + " goes to the new one"
		m.composer.Placeholder = ansi.Truncate(hint, max(width-3, 1), "…")
	}
	status := highlightStyle.Render(m.composerTitle())
	if typing := typingText(room.Typing); typing != "" {
		if m.composerTitle() != "" {
			status += " · "
		}
		status += subtleStyle.Italic(true).Render(typing)
	}
	lines := strings.Split(ansi.Truncate(status, max(width, 1), "…")+"\n"+m.composer.View(), "\n")
	var avatar []string
	if m.composerAvatar() {
		avatar = m.avatarLines(m.client.MyAvatar(m.openRoom), m.client.UserID())
	}
	for i, line := range lines {
		switch {
		case i < len(avatar):
			line = avatar[i] + " " + line
		case len(avatar) > 0:
			line = indent + line
		}
		lines[i] = " " + line
	}
	return strings.Join(lines, "\n")
}

func typingText(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0] + " is typing..."
	case 2, 3:
		return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1] + " are typing..."
	}
	return "several people are typing..."
}

// composerTitle is the label above the input: what the next message does, and how
// many drafts come after it.
func (m model) composerTitle() string {
	title := m.draftTitle()
	if n := m.waiting(); n > 0 {
		if title != "" {
			title += ", "
		}
		title += "THEN " + strings.ToUpper(plural(n, "draft"))
	}
	return title
}

func (m model) draftTitle() string {
	where := ""
	if m.inThread {
		where = " IN THREAD"
	}
	switch {
	case m.editing != "":
		return "EDITING"
	case m.replyTo != "":
		if i := indexOf(m.timeline, m.replyTo); i >= 0 {
			return "REPLYING TO " + strings.ToUpper(m.timeline[i].SenderName) + where
		}
		return "REPLYING" + where
	}
	return strings.TrimSpace(where)
}

func (m model) openRoomData() *matrix.Room {
	return m.roomByID(m.openRoom)
}

func viewTooSmallContent(m model) string {
	content := fmt.Sprintf("Terminal too small\n%dx%d, needs %dx%d", m.width, m.height, minWidth, minHeight)
	content = lipgloss.NewStyle().Align(lipgloss.Center).Render(content)
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, content)
}
