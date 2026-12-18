package ui

import (
	"fmt"
	"strings"

	"github.com/MattiaPun/MxTUI/internal/matrix"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	overlay "github.com/rmhubbert/bubbletea-overlay"
)

func (m model) View() string {
	if m.width < minWidth || m.height < minHeight {
		return viewTooSmallContent(m)
	}

	base := m.BaseView()

	if popup := m.e2eePopup(); popup != "" && m.viewMode == viewMain {
		return overlay.New(ContentModel{Content: popup}, BackgroundWrapper{RenderedView: base}, overlay.Center, overlay.Center, 0, 0).View()
	}

	if m.confirmLogout {
		content := popupStyle.Render(lipgloss.JoinVertical(lipgloss.Center,
			lipgloss.NewStyle().Bold(true).Render("Log out?"),
			"",
			"This signs out this session and wipes local state.",
			"",
			subtleStyle.Render("[y] Log out   [n] Cancel"),
		))
		return overlay.New(ContentModel{Content: content}, BackgroundWrapper{RenderedView: base}, overlay.Center, overlay.Center, 0, 0).View()
	}

	if m.showHelp {
		return overlay.New(m.helpModel, BackgroundWrapper{RenderedView: base}, overlay.Center, overlay.Center, 0, 0).View()
	}

	return base
}

// layout holds the inner sizes (without borders) of the Draft C columns.
type layout struct {
	rail      bool
	listW     int
	mainW     int
	listH     int
	timelineH int
}

func (m model) layout() layout {
	l := layout{rail: m.width >= railBreakpoint}
	l.listW = max(20, m.width*20/100)
	used := l.listW + 2
	if l.rail {
		used += railWidth + 2
	}
	l.mainW = m.width - used - 2
	l.listH = m.height - 2
	l.timelineH = m.height - (composerInner + 2) - 2
	return l
}

// Content area of the timeline: one cell of padding each side, header + blank line on top.
func (m model) timelineWidth() int      { return max(m.layout().mainW-2, 10) }
func (m model) timelineBodyHeight() int { return max(m.layout().timelineH-2, 1) }
func (m model) roomListHeight() int     { return max(m.layout().listH-3, 1) }

// box renders content into a bordered pane of an exact inner size.
func box(style lipgloss.Style, w, h int, content string) string {
	lines := strings.Split(content, "\n")
	if len(lines) > h {
		lines = lines[:h]
	}
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, w-2, "…")
	}
	return style.Padding(0, 1).Width(w).Height(h).Render(strings.Join(lines, "\n"))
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

	l := m.layout()
	var cols []string

	if l.rail {
		// ponytail: Home only until spaces land in phase 4
		rail := box(borderStyle, railWidth, l.listH, highlightStyle.Bold(true).Render("H"))
		cols = append(cols, rail)
	}

	cols = append(cols, box(m.border(focusRooms), l.listW, l.listH, m.roomListContent(l.listW-2)))

	timeline := box(m.border(focusTimeline), l.mainW, l.timelineH, m.timelineContent())
	composer := box(borderStyle, l.mainW, composerInner, m.composerContent())
	cols = append(cols, lipgloss.JoinVertical(lipgloss.Left, timeline, composer))

	return lipgloss.JoinHorizontal(lipgloss.Top, cols...)
}

func (m model) roomListContent(width int) string {
	unread := 0
	for _, r := range m.rooms {
		if r.Unread > 0 {
			unread++
		}
	}
	header := lipgloss.NewStyle().Bold(true).Render("HOME")
	summary := subtleStyle.Render(fmt.Sprintf("%d rooms · %d unread", len(m.rooms), unread))

	lines := []string{header, summary, ""}
	if len(m.rooms) == 0 {
		empty := "No rooms yet"
		if m.syncMode == matrix.ModeConnecting || m.syncMode == matrix.ModeOffline {
			empty = "Loading rooms..."
		}
		lines = append(lines, subtleStyle.Render(empty))
		return strings.Join(lines, "\n")
	}

	height := m.roomListHeight()
	for i := m.roomsOffset; i < len(m.rooms) && i < m.roomsOffset+height; i++ {
		lines = append(lines, m.roomLine(m.rooms[i], i, width))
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
	}

	nameWidth := width - lipgloss.Width(cursor) - lipgloss.Width(right) - 1
	name := ansi.Truncate(r.Name, max(nameWidth, 1), "…")
	gap := strings.Repeat(" ", max(width-lipgloss.Width(cursor)-lipgloss.Width(name)-lipgloss.Width(right), 1))

	nameStyle := lipgloss.NewStyle()
	if r.Unread > 0 || r.Highlight > 0 {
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

	return cursor + nameStyle.Render(name) + gap + right
}

func (m model) composerContent() string {
	room := m.openRoomData()
	if room == nil {
		return "\n" + subtleStyle.Render("> select a room")
	}
	// ponytail: read-only until phase 2 brings the composer
	return "\n" + subtleStyle.Render("> message "+room.Name)
}

func (m model) openRoomData() *matrix.Room {
	for i := range m.rooms {
		if m.rooms[i].ID == m.openRoom {
			return &m.rooms[i]
		}
	}
	return nil
}

func viewTooSmallContent(m model) string {
	content := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Padding(0, 1).
		Align(lipgloss.Center).
		Render("Viewport too small")

	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, content)
}
