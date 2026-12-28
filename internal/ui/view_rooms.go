package ui

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/MattiaPun/MxTUI/internal/config"
	"github.com/MattiaPun/MxTUI/internal/matrix"
	"github.com/charmbracelet/x/ansi"
)

const directoryRows = 8 // Most results shown at once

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
		if r.HasUnread() {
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
	open := m.rs.popup != ropPoll || m.syncPoll()
	s := m.rs
	width := m.popupWidth(popupText)
	name := "this room"
	if room := m.roomByID(s.room); room != nil {
		name = matrix.OneLine(room.Name)
	}
	name = ansi.Truncate(name, width-16, "…")

	var title string
	var body, hints []string
	switch s.popup {
	case ropNone:
		return ""

	case ropInvite:
		title = "Invite to " + name
		if room := m.roomByID(s.room); room != nil {
			what := "a room"
			if room.Space {
				what = "a space"
			} else if room.IsDirect {
				what = "a direct chat"
			}
			who := ansi.Truncate(matrix.OneLine(room.Inviter), 2*width, "…")
			body = []string{who + " invited you to " + what + "."}
		}
		hints = []string{"[y] Join", "[n] Decline", "[esc] Later"}

	case ropJoin:
		title = "Join this room?"
		body = []string{highlightStyle.Render(ansi.Truncate(matrix.OneLine(s.room), 2*width, "…")), "", "You are not in this room yet."}
		hints = []string{"[y] Join", "[n] Cancel"}

	case ropLeave:
		title = "Leave " + name + "?"
		body = []string{"You may need a new invite to come back. Forgetting it also removes its history from your account."}
		hints = []string{"[y] Leave", "[f] Leave and forget", "[n] Cancel"}

	case ropDirectory:
		title = "Join a room"
		hints = []string{"[enter] Search or join", "[up/down] Select", "[esc] Close"}

	case ropRole:
		title = ansi.Truncate("Role of "+matrix.OneLine(s.user), width, "…")
		for i, power := range s.roles {
			cursor := "  "
			if i == s.idx {
				cursor = cursorFocusedStyle.Render("> ")
			}
			role := roleName(power)
			if role == "" || s.info != nil && power == s.info.info.DefaultPower {
				role = "member"
			}
			body = append(body, cursor+role)
		}
		if s.info != nil && s.idx < len(s.roles) && s.roles[s.idx] == s.info.info.MyPower {
			body = append(body, "", warningStyle.Render("This is your own level: you cannot take it back."))
		}
		hints = []string{"[up/down] Select", "[enter] Set", "[esc] Cancel"}

	case ropPinned:
		title = "Pinned in " + name
		hints = []string{"[enter] Go to", "[" + join(config.AppConfig.Keybinds.Messages.Pin) + "] Unpin", "[up/down] Select", "[esc] Close"}

	case ropCreate:
		title = "Create a room"
		if s.create.Space {
			title = "Create a space"
		}
		if s.create.Parent != "" {
			title += " in " + name
		}
		body = m.createLines()
		hints = []string{"[tab] Next", "[space] Switch", "[enter] Create", "[esc] Cancel"}

	case ropNotify:
		title = "Notifications of " + name
		for i, level := range notifyLevels {
			cursor := "  "
			if i == s.idx {
				cursor = cursorFocusedStyle.Render("> ")
			}
			body = append(body, cursor+notifyName(level))
		}
		hints = []string{"[up/down] Select", "[enter] Set", "[esc] Cancel"}

	case ropReactions:
		title = "Reactions"
		hints = []string{"[up/down] Scroll", "[esc] Close"}

	case ropForward:
		title = "Forward to"
		hints = []string{"[enter] Forward", "[up/down] Select", "[esc] Cancel"}

	case ropForwardOK:
		title = "Forward without encryption?"
		to := s.target
		if room := m.roomByID(s.target); room != nil {
			to = matrix.OneLine(room.Name)
		}
		text := ansi.Truncate(to, 2*width, "…") + " is not encrypted: the server can read what you forward there."
		if i := indexOf(m.timeline, s.user); i >= 0 && m.timeline[i].Media != nil && m.timeline[i].Media.File != nil {
			text += " It also gets the key of the file."
		}
		body = []string{text}
		hints = []string{"[y] Forward", "[n] Cancel"}

	case ropLinks:
		title = "Open a link"
		hints = []string{"[up/down] Select", "[enter] Open", "[esc] Cancel"}

	case ropPoll:
		title = "Vote"
		hints = []string{"[up/down] Select", "[enter] Vote", "[esc] Cancel"}
		if s.poll.Poll.Max > 1 {
			title = fmt.Sprintf("Vote for up to %d answers", s.poll.Poll.Max)
			hints = append([]string{"[space] Pick"}, hints...)
		}
		if keys := config.AppConfig.Keybinds.Messages.EndPoll; len(keys) > 0 && m.canEndPoll() {
			hints = slices.Insert(hints, len(hints)-1, "["+keys[0]+"] End poll")
		}
		if !open {
			s.err, hints = "The poll has ended", []string{"[esc] Close"}
		}

	case ropPrompt:
		title = map[int]string{
			promptDM: "New direct chat", promptInvite: "Invite to " + name,
			promptKick: "Remove " + s.user, promptBan: "Ban " + s.user, promptUpload: "Send a file to " + name,
			promptDelete: "Delete message", promptReport: "Report message to the admins of your server",
			promptCaption: "Send " + s.file.name,
			promptName:    "Name of " + name, promptTopic: "Topic of " + name,
		}[s.prompt]
		title = ansi.Truncate(matrix.OneLine(title), width, "…")
		body = []string{s.input.View()}
		hints = []string{"[enter] Confirm", "[esc] Cancel"}
		if s.prompt == promptUpload {
			hints = []string{"[tab] Complete", "[enter] Next", "[esc] Cancel"}
		}
		if s.prompt == promptCaption {
			hints = []string{"[enter] Send", "[esc] Cancel"}
		}
	}

	var failed []string
	if s.err != "" {
		failed = append([]string{""}, clip(wrap(warningStyle.Render(matrix.OneLine(s.err)), width), errorRows)...)
	}
	if s.busy {
		hints = []string{"Working..."}
	}
	if s.popup == ropDirectory {
		// Lines around the results: title, input, heading, two blanks, and the hints below a blank
		rows := m.popupHeight() - 5 - len(failed) - 1 - len(flow(hints, width))
		body = append([]string{s.input.View(), ""}, m.directoryLines(width, clamp(rows, 1, directoryRows))...)
	}
	if s.popup == ropLinks { // Lines around them: title, and a blank on each side
		body = s.linkLines(width, max(m.popupHeight()-3-len(failed)-len(flow(hints, width)), 1))
	}
	if s.popup == ropPoll {
		question := clip(wrap(s.poll.Poll.Question, width), pollQuestion)
		// Lines around the answers: title, three blanks, the question and the hints
		rows := m.popupHeight() - 4 - len(question) - len(failed) - len(flow(hints, width))
		body = append(append(question, ""), m.pollRows(width, max(rows, 1))...)
	}
	if s.popup == ropForward {
		// Lines around the rooms: title, input, three blanks and the hints
		rows := m.popupHeight() - 5 - len(failed) - len(flow(hints, width))
		body = append([]string{s.input.View(), ""}, m.forwardLines(width, clamp(rows, 1, directoryRows))...)
	}
	if s.popup == ropReactions { // Lines around them: title, and a blank on each side
		lines := m.reactionLines(width)
		rows := max(m.popupHeight()-3-len(flow(hints, width)), 1)
		start := clamp(s.idx, 0, max(len(lines)-rows, 0))
		body = lines[start:min(start+rows, len(lines))]
	}
	if s.popup == ropPinned {
		// Title, a blank line below it, and the hints below another one
		rows := m.popupHeight() - 3 - len(failed) - len(flow(hints, width))
		body = m.pinnedLines(width, max(rows, 1))
	}
	return m.popup(popupText, boldStyle.Render(title), append(body, failed...), hints...)
}

const errorRows = 3 // Most lines of an error in a popup

// clip keeps the first n lines and marks what it cut.
func clip(lines []string, n int) []string {
	if len(lines) <= n {
		return lines
	}
	lines = lines[:n]
	lines[n-1] = ansi.Truncate(lines[n-1], lipgloss.Width(lines[n-1])-1, "") + "…"
	return lines
}

func (m model) directoryLines(width, rows int) []string {
	s := m.rs
	where := "Public rooms on your server"
	if server, _ := matrix.ParseDirectoryQuery(s.searched); server != "" {
		where = ansi.Truncate("Public rooms on "+matrix.OneLine(server), width, "…")
	}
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
	start := clamp(s.idx-rows+1, 0, len(s.results)-1)
	for i := start; i < min(start+rows, len(s.results)); i++ {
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

func (m model) createLines() []string {
	s := m.rs
	check := func(on bool) string {
		if on {
			return "[x]"
		}
		return "[ ]"
	}
	var lines []string
	for _, row := range s.createRows() {
		in := s.form[row]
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
		lines = append(lines, cursor+lipgloss.NewStyle().Width(createLabel-2).Render(label)+value)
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
		if s.info.CanName {
			keys = append(keys, "[r] Name")
		}
		if s.info.CanTopic {
			keys = append(keys, "[t] Topic")
		}
		if s.idx < len(members) && m.client != nil && members[s.idx].ID != m.client.UserID() {
			mem := members[s.idx]
			if mem.Membership != "ban" {
				keys = append(keys, "[d] Chat")
			}
			keys = append(keys, "[v] Verify")
			if mem.Ignored {
				keys = append(keys, "[g] Unignore")
			} else {
				keys = append(keys, "[g] Ignore")
			}
			if canKick(s.info, mem) {
				keys = append(keys, "[x] Remove")
			}
			if canRole(s.info, mem) {
				keys = append(keys, "[p] Role")
			}
			if canBan(s.info, mem) {
				if mem.Membership == "ban" {
					keys = append(keys, "[b] Unban")
				} else {
					keys = append(keys, "[b] Ban")
				}
			}
		}
		rows := max(height-len(lines)-2-len(flow(keys, width)), 1) // Blank, status and keys below
		start := clamp(s.idx-rows/2, 0, len(members)-rows)
		for i := start; i < min(start+rows, len(members)); i++ {
			lines = append(lines, memberLine(members[i], s.presence[members[i].ID], i == s.idx, width))
		}
	}

	footer := []string{warningStyle.Render(matrix.OneLine(m.status))}
	for _, l := range flow(keys, width) {
		footer = append(footer, subtleStyle.Render(l))
	}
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
	if mem.Ignored {
		right = append(right, subtleStyle.Render("ignored"))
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
