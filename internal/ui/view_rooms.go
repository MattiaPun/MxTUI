package ui

import (
	"fmt"
	"math"
	"strings"

	"github.com/MattiaPun/MxTUI/internal/config"
	"github.com/MattiaPun/MxTUI/internal/matrix"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

const directoryRows = 8 // Results shown at once

// railContent draws Home and the spaces: an initial each, with a dot for
// unread rooms, two lines per entry.
func (m model) railContent(height int) string {
	type entry struct{ id, name string }
	entries := []entry{{"", "H"}}
	selected := 0
	for _, s := range m.spaces() {
		if s.ID == m.rs.space {
			selected = len(entries)
		}
		entries = append(entries, entry{s.ID, strings.ToUpper(matrix.OneLine(s.Name))})
	}
	unread := make(map[string]bool)
	for _, r := range m.rooms {
		if r.Unread > 0 {
			for _, space := range r.Spaces {
				unread[space] = true
			}
		}
	}

	visible := max(height/2, 1)
	start := max(selected-visible+1, 0)
	var lines []string
	for i := start; i < min(start+visible, len(entries)); i++ {
		style := lipgloss.NewStyle()
		if i == selected {
			style = highlightStyle.Bold(true)
		}
		initial := ansi.Truncate(entries[i].name, 1, "")
		if initial == "" {
			initial = ansi.Truncate(entries[i].name, 2, "") // Wide, such as an emoji: no space for a dot
		} else if unread[entries[i].id] {
			initial += "•"
		}
		lines = append(lines, style.Render(initial), "")
	}
	return strings.Join(lines, "\n")
}

// roomPopup renders the open room popup, or "" when there is none.
func (m model) roomPopup() string {
	s := m.rs
	title := lipgloss.NewStyle().Bold(true)
	width := min(60, m.width-8)
	s.input.Width = min(s.input.Width, width-lipgloss.Width(s.input.Prompt)-1) // One cell for the cursor
	name := "this room"
	if room := m.roomByID(s.room); room != nil {
		name = matrix.OneLine(room.Name)
	}
	name = ansi.Truncate(name, width-16, "…")

	var lines []string
	var keys string
	switch s.popup {
	case ropNone:
		return ""

	case ropInvite:
		lines = []string{title.Render("Invite to " + name)}
		if room := m.roomByID(s.room); room != nil {
			what := "a room"
			if room.Space {
				what = "a space"
			} else if room.IsDirect {
				what = "a direct chat"
			}
			lines = append(lines, "", matrix.OneLine(room.Inviter)+" invited you to "+what+".")
		}
		keys = "[y] Join   [n] Decline   [esc] Later"

	case ropLeave:
		lines = []string{title.Render("Leave " + name + "?"), "",
			"You may need a new invite to come back. Forgetting it also",
			"removes its history from your account."}
		keys = "[y] Leave   [f] Leave and forget   [n] Cancel"

	case ropDirectory:
		lines = append([]string{title.Render("Join a room"), "", s.input.View(), ""}, m.directoryLines(width)...)
		keys = "[enter] Search or join   [up/down] Select   [esc] Close"

	case ropCreate:
		lines = m.createLines(name, width)
		keys = "[tab] Next   [space] Switch   [enter] Create   [esc] Cancel"

	case ropNotify:
		lines = []string{title.Render("Notifications of " + name), ""}
		for i, level := range notifyLevels {
			cursor := "  "
			if i == s.idx {
				cursor = cursorFocusedStyle.Render("> ")
			}
			lines = append(lines, cursor+notifyName(level))
		}
		keys = "[up/down] Select   [enter] Set   [esc] Cancel"

	case ropPrompt:
		head := map[int]string{
			promptDM: "New direct chat", promptInvite: "Invite to " + name,
			promptKick: "Remove " + s.user, promptBan: "Ban " + s.user, promptUpload: "Send a file to " + name,
		}[s.prompt]
		lines = []string{title.Render(matrix.OneLine(head)), "", s.input.View()}
		keys = "[enter] Confirm   [esc] Cancel"
		if s.prompt == promptUpload {
			keys = "[tab] Complete   [enter] Send   [esc] Cancel"
		}
	}

	if s.err != "" {
		lines = append(lines, "", warningStyle.Width(width).Render(matrix.OneLine(s.err)))
	}
	if s.busy {
		keys = "Working..."
	}
	lines = append(lines, "", subtleStyle.Render(keys))
	// Wraps what does not fit a narrow terminal
	return popupStyle.Render(lipgloss.NewStyle().Width(width).Render(strings.Join(lines, "\n")))
}

func (m model) directoryLines(width int) []string {
	s := m.rs
	where := "Public rooms on your server"
	if s.room != "" && s.searched == "" {
		where = "Rooms in this space"
	}
	lines := []string{subtleStyle.Render(where)}
	switch {
	case s.loading:
		return append(lines, subtleStyle.Render("Loading..."))
	case len(s.results) == 0:
		return append(lines, subtleStyle.Render("No rooms found"))
	}
	start := clamp(s.idx-directoryRows+1, 0, len(s.results)-1)
	for i := start; i < min(start+directoryRows, len(s.results)); i++ {
		r := s.results[i]
		cursor := "  "
		if i == s.idx {
			cursor = cursorFocusedStyle.Render("> ")
		}
		right := plural(r.Members, "member")
		if r.Space {
			right = "space · " + right
		}
		if r.Joined {
			right = "joined"
		}
		text := matrix.OneLine(r.Name)
		if r.Topic != "" {
			text += " · " + matrix.OneLine(r.Topic)
		}
		text = ansi.Truncate(text, max(width-3-lipgloss.Width(right), 1), "…")
		gap := strings.Repeat(" ", max(width-2-lipgloss.Width(text)-lipgloss.Width(right), 1))
		lines = append(lines, cursor+text+gap+subtleStyle.Render(right))
	}
	return lines
}

func (m model) createLines(parent string, width int) []string {
	s := m.rs
	head := "Create a room"
	if s.create.Space {
		head = "Create a space"
	}
	if s.create.Parent != "" {
		head += " in " + parent
	}
	check := func(on bool) string {
		if on {
			return "[x]"
		}
		return "[ ]"
	}
	lines := []string{lipgloss.NewStyle().Bold(true).Render(head), ""}
	for _, row := range s.createRows() {
		in := s.form[row]
		in.Width = min(in.Width, width-14-lipgloss.Width(in.Prompt)) // Marker, label and cursor
		var label, value string
		switch row {
		case rowName:
			label, value = "Name", in.View()
		case rowTopic:
			label, value = "Topic", in.View()
		case rowAlias:
			label, value = "Address", in.View()
		case rowSpace:
			label, value = "Space", check(s.create.Space)+" groups other rooms"
		case rowPublic:
			label, value = "Public", check(s.create.Public)+" anyone can find and join"
		case rowEncrypted:
			label, value = "Encrypted", check(s.create.Encrypted)+" cannot be turned off later"
		}
		cursor := "  "
		if row == s.row {
			cursor = cursorFocusedStyle.Render("> ")
		}
		lines = append(lines, cursor+lipgloss.NewStyle().Width(11).Render(label)+value)
	}
	return lines
}

// infoContent is the full-screen room info view: the room on top, then the
// member list, then the keys.
func (m model) infoContent(width, height int) string {
	s := m.rs.info
	room := m.roomByID(s.room)
	if room == nil {
		return ""
	}
	kb := config.AppConfig.Keybinds
	field := func(name, value string) string {
		return subtleStyle.Render(lipgloss.NewStyle().Width(15).Render(name)) + value
	}

	var avatar []string
	if avatarsOn() && width >= 70 {
		avatar = m.art.art[artKey{room.Avatar, infoAvatarW, infoAvatarH}].lines
	}
	side := 0
	if len(avatar) > 0 {
		side = infoAvatarW + 2
	}

	lines := []string{lipgloss.NewStyle().Bold(true).Render(matrix.OneLine(room.Name)), ""}
	if room.Topic != "" {
		topic := strings.Split(lipgloss.NewStyle().Width(max(width-15-side, 10)).Render(matrix.OneLine(room.Topic)), "\n")
		for i, line := range topic[:min(len(topic), 3)] {
			lines = append(lines, field([]string{"Topic", "", ""}[i], line))
		}
	}
	if room.Alias != "" {
		lines = append(lines, field("Address", matrix.OneLine(room.Alias)))
	}
	lines = append(lines, field("ID", matrix.OneLine(room.ID)))
	encryption := "not encrypted"
	if room.Encrypted {
		encryption = "end-to-end encrypted"
		if label := m.trustLabel(room.ID); label != "" {
			encryption += "  " + label
		}
	}
	lines = append(lines, field("Encryption", encryption))
	lines = append(lines, field("Notifications", notifyName(room.Notify)))
	switch {
	case room.Favourite:
		lines = append(lines, field("Tag", "favourite"))
	case room.LowPriority:
		lines = append(lines, field("Tag", "low priority"))
	}
	if side > 0 {
		for len(lines) < infoAvatarH {
			lines = append(lines, "")
		}
		for i := range lines {
			left := strings.Repeat(" ", infoAvatarW)
			if i < len(avatar) {
				left = avatar[i]
			}
			lines[i] = left + "  " + lines[i]
		}
	}
	lines = append(lines, "")

	keys := []string{"[esc] Close", "[" + join(kb.Rooms.Notifications) + "] Notifications", "[" + join(kb.Rooms.ToggleFavourite) + "] Favourite", "[" + join(kb.Rooms.LeaveRoom) + "] Leave"}
	switch {
	case s.err != "":
		lines = append(lines, warningStyle.Render(matrix.OneLine(s.err)))
	case !s.loaded:
		lines = append(lines, subtleStyle.Render("Loading members..."))
	default:
		members := s.info.Members
		joined := 0
		for _, mem := range members {
			if mem.Membership == "join" {
				joined++
			}
		}
		lines = append(lines, lipgloss.NewStyle().Bold(true).Render(plural(joined, "member")))
		if s.info.CanInvite {
			keys = append(keys, "[i] Invite")
		}
		if s.idx < len(members) && m.client != nil && members[s.idx].ID != m.client.UserID() {
			mem := members[s.idx]
			if mem.Membership != "ban" {
				keys = append(keys, "[d] Chat")
			}
			keys = append(keys, "[v] Verify")
			if canKick(s.info, mem) {
				keys = append(keys, "[x] Remove")
			}
			if canBan(s.info, mem) {
				if mem.Membership == "ban" {
					keys = append(keys, "[b] Unban")
				} else {
					keys = append(keys, "[b] Ban")
				}
			}
		}
		rows := max(height-len(lines)-2-len(wrap(strings.Join(keys, "  "), width)), 1) // Blank, status and keys below
		start := clamp(s.idx-rows/2, 0, len(members)-rows)
		for i := start; i < min(start+rows, len(members)); i++ {
			lines = append(lines, memberLine(members[i], s.presence[members[i].ID], i == s.idx, width))
		}
	}

	footer := append([]string{warningStyle.Render(matrix.OneLine(m.status))}, wrap(subtleStyle.Render(strings.Join(keys, "  ")), width)...)
	body := max(height-len(footer), 0)
	for len(lines) < body {
		lines = append(lines, "")
	}
	lines = append(lines[:body], footer...)
	return strings.Join(lines, "\n")
}

func memberLine(mem matrix.Member, presence string, selected bool, width int) string {
	cursor := "  "
	if selected {
		cursor = cursorFocusedStyle.Render("> ")
	}
	dot := presenceDot(presence)
	if dot == "" {
		dot = "  "
	}
	var right []string
	if mem.Verified {
		right = append(right, specialStyle.Render("✓ verified"))
	}
	switch mem.Membership {
	case "invite":
		right = append(right, "invited")
	case "ban":
		right = append(right, warningStyle.Render("banned"))
	case "knock":
		right = append(right, "asks to join")
	}
	if role := roleName(mem.Power); role != "" {
		right = append(right, role)
	}
	rightText := strings.Join(right, "  ")
	name := nickStyle(mem.ID).Render(matrix.OneLine(mem.Name)) + subtleStyle.Render("  "+matrix.OneLine(mem.ID))
	name = ansi.Truncate(name, max(width-5-lipgloss.Width(rightText), 1), "…")
	gap := strings.Repeat(" ", max(width-4-lipgloss.Width(name)-lipgloss.Width(rightText), 1))
	return cursor + dot + name + gap + rightText
}

// presenceDot is empty when the presence is unknown.
func presenceDot(presence string) string {
	switch presence {
	case "online":
		return specialStyle.Render("● ")
	case "unavailable":
		return warningStyle.Render("● ")
	case "offline":
		return subtleStyle.Render("○ ")
	}
	return ""
}

// roleName names a power level the way other clients do.
func roleName(power int) string {
	switch {
	case power == math.MaxInt:
		return "creator"
	case power >= 100:
		return "admin"
	case power >= 50:
		return "moderator"
	case power == 0:
		return ""
	}
	return fmt.Sprintf("power %d", power)
}
