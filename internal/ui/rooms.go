package ui

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/MattiaPun/MxTUI/internal/config"
	"github.com/MattiaPun/MxTUI/internal/matrix"
)

// Spaces, room list sections, the room popups (invite, leave, directory,
// create, prompts) and the room info view.

const (
	ropNone      = iota
	ropInvite    // Accept or decline an invite
	ropLeave     // Confirm leaving
	ropDirectory // Join by address, search the directory, browse a space
	ropCreate    // Create a room or space
	ropPrompt    // One line of text, see the prompt consts
	ropNotify    // Notification level of a room
	ropPoll      // Vote in a poll, see polls.go
	ropRole      // Role of a member
	ropPinned    // Pinned messages, see pins.go
	ropJoin      // Confirm joining a room that is not in the list, see askJoin
	ropLinks     // Pick a link of a message, see links.go
	ropReactions // Who reacted to a message, see reactions.go
	ropForward   // Pick the room to forward a message to, see forward.go
	ropForwardOK // Confirm forwarding out of encryption
)

// What a prompt is for.
const (
	promptDM = iota
	promptInvite
	promptKick
	promptBan
	promptUpload
	promptDelete
	promptReport
	promptCaption
	promptName
	promptTopic
)

// Rows of the create form.
const (
	rowName = iota
	rowTopic
	rowSpace
	rowPublic
	rowAlias
	rowEncrypted
)

type roomState struct {
	space    string // Selected space, empty for Home
	openNext string // Room to open once sync brings it
	info     *infoState

	popup  int
	opened int      // Counts the popups, to know whose result comes in
	room   string   // Room the popup is about
	via    []string // Servers to join it through, for ropJoin
	user   string   // Member or message the prompt is about
	target string   // Room picked for ropForward, by ID: the list reorders
	err    string
	busy   bool
	prompt int
	input  textinput.Model
	file   outgoing // For promptCaption

	links  []string        // For ropLinks
	poll   *matrix.Message // For ropPoll, as it was when the popup opened
	picked []string        // Answer IDs
	ending bool            // The end key was pressed once in ropPoll

	results  []matrix.PublicRoom
	idx      int
	searched string // Query the results belong to
	loading  bool

	pinned []matrix.Message // Newest pin first
	roles  []int            // Power levels to pick from

	form   map[int]textinput.Model // Text rows by row const
	row    int                     // Selected row const
	create matrix.NewRoom          // The switches; text is read from form
}

// infoState is the full-screen room info view.
type infoState struct {
	room     string
	loaded   bool
	err      string
	info     matrix.RoomInfo
	idx      int
	presence map[string]string
}

// roomResultMsg ends an action started from a popup or a slash command.
type roomResultMsg struct {
	from   int    // The popup that waits for it, see roomState.opened
	open   string // Room to open, set even if a later step failed
	status string
	err    error
}

type directoryMsg struct {
	space string // Space the popup was opened for
	query string
	rooms []matrix.PublicRoom
	err   error
}

type roomInfoMsg struct {
	room string
	info matrix.RoomInfo
	err  error
}

type presenceMsg struct {
	room     string
	presence map[string]string
}

func (s *roomState) open(popup int, room string) {
	s.popup, s.room, s.err, s.busy = popup, room, "", false
	s.opened++
}

func (s *roomState) ask(prompt int, room, user string) tea.Cmd {
	s.open(ropPrompt, room)
	s.prompt, s.user = prompt, user
	label := "Reason (optional): "
	if prompt == promptDM || prompt == promptInvite {
		label = "User: "
	}
	switch prompt {
	case promptUpload:
		label = "File: "
	case promptName:
		label = "Name: "
	case promptTopic:
		label = "Topic: "
	case promptCaption:
		label = "Caption (optional): "
	}
	s.input = newInput(label)
	return s.input.Focus()
}

// askJoin asks before joining a room that something else named, such as a
// link. address is an alias or a room ID, via the servers that know it.
func (s *roomState) askJoin(address string, via []string) {
	s.open(ropJoin, address)
	s.via = via
}

// --- COMMANDS ---

func roomCmd(status string, fn func(ctx context.Context) (string, error)) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		open, err := fn(ctx)
		return roomResultMsg{open: open, status: status, err: err}
	}
}

// memberCmd runs an action that opens no room.
func memberCmd(status string, fn func(ctx context.Context) error) tea.Cmd {
	return roomCmd(status, func(ctx context.Context) (string, error) { return "", fn(ctx) })
}

// directoryCmd lists the rooms of a space, or searches the directory.
func directoryCmd(client *matrix.Client, space, query string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		msg := directoryMsg{space: space, query: query}
		if space != "" && query == "" {
			msg.rooms, msg.err = client.SpaceRooms(ctx, space)
		} else {
			msg.rooms, msg.err = client.Directory(ctx, query)
		}
		return msg
	}
}

func roomInfoCmd(client *matrix.Client, room string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		info, err := client.RoomInfo(ctx, room)
		return roomInfoMsg{room: room, info: info, err: err}
	}
}

// Larger rooms show no presence: it takes one request per member.
const presenceMembers = 30

func presenceCmd(client *matrix.Client, room string, members []matrix.Member) tea.Cmd {
	var users []string
	for _, mem := range members {
		if mem.Membership == "join" {
			users = append(users, mem.ID)
		}
	}
	if len(users) > presenceMembers {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		return presenceMsg{room: room, presence: client.Presence(ctx, users)}
	}
}

// --- MESSAGES ---

// handleRoomMsg handles the messages of this file. ok is false for others.
func (m model) handleRoomMsg(msg tea.Msg) (model, tea.Cmd, bool) {
	s := &m.rs
	switch msg := msg.(type) {
	case roomResultMsg:
		return m, m.handleRoomResult(msg), true

	case directoryMsg:
		if s.popup != ropDirectory || msg.space != s.room || msg.query != s.searched {
			return m, nil, true // Closed, another space, or an older search
		}
		s.loading, s.results, s.idx = false, msg.rooms, 0
		if msg.err != nil {
			s.err = msg.err.Error()
		}
		return m, nil, true

	case pinnedMsg:
		if s.popup == ropPinned && s.room == msg.room {
			s.loading, s.pinned = false, msg.msgs
		}
		return m, nil, true

	case roomInfoMsg:
		if s.info == nil || s.info.room != msg.room || m.client == nil {
			return m, nil, true
		}
		next := *s.info // Bubble Tea copies the model: do not change the old one
		next.loaded = true
		if msg.err != nil {
			next.err = msg.err.Error()
			s.info = &next
			return m, nil, true
		}
		next.info, next.err = msg.info, ""
		next.idx = clamp(next.idx, 0, len(msg.info.Members)-1)
		s.info = &next
		return m, presenceCmd(m.client, msg.room, msg.info.Members), true

	case presenceMsg:
		if s.info != nil && s.info.room == msg.room {
			next := *s.info
			next.presence = msg.presence
			s.info = &next
		}
		return m, nil, true
	}
	return m, nil, false
}

func (m *model) handleRoomResult(msg roomResultMsg) tea.Cmd {
	s := &m.rs
	if m.client == nil {
		return nil // Logged out meanwhile
	}
	waits := s.busy && msg.from == s.opened
	if msg.err != nil {
		log.Printf("[ROOMS] %s: %v", msg.status, msg.err)
		if waits && msg.open == "" {
			s.busy, s.err = false, msg.err.Error() // Keep the popup, so nothing typed is lost
			return nil
		}
		m.status = msg.err.Error()
	} else {
		m.status = msg.status
	}
	if waits {
		s.open(ropNone, "")
	}
	if msg.open != "" {
		s.openNext = msg.open
		s.info = nil
		status := m.status
		cmd := m.openWhenSynced()
		m.status = status
		return cmd
	}
	if s.info != nil {
		return roomInfoCmd(m.client, s.info.room) // The member list changed
	}
	return nil
}

// openWhenSynced opens the room the user just joined or created, once it is
// in the room list. It never takes the user away from a draft.
func (m *model) openWhenSynced() tea.Cmd {
	room := m.roomByID(m.rs.openNext)
	if room == nil || room.Invite {
		return nil
	}
	m.rs.openNext = ""
	if m.activePopup() != "" || strings.TrimSpace(m.composer.Value()) != "" {
		return nil
	}
	if room.Space {
		m.selectSpace(room.ID)
		return nil
	}
	// Stay in the space: a new room arrives before its link to the space
	m.selectRoom(room.ID)
	m.fixRoomsOffset()
	return m.showRoom(*room)
}

// --- SPACES AND SECTIONS ---

func (m model) roomByID(roomID string) *matrix.Room {
	for i := range m.rooms {
		if roomID != "" && m.rooms[i].ID == roomID {
			return &m.rooms[i]
		}
	}
	return nil
}

// spaces are the entries of the rail, by name: the top-level spaces, and the
// selected one when it is a subspace. Spaces that contain each other are all
// top-level, or none of them would show.
func (m model) spaces() []matrix.Room {
	parents := make(map[string][]string)
	for _, r := range m.rooms {
		parents[r.ID] = r.Spaces
	}
	var out []matrix.Room
	for _, r := range m.rooms {
		nested := slices.ContainsFunc(r.Spaces, func(p string) bool { return !slices.Contains(parents[p], r.ID) })
		if r.Space && !r.Invite && (!nested || r.ID == m.rs.space) {
			out = append(out, r)
		}
	}
	slices.SortStableFunc(out, func(a, b matrix.Room) int {
		return strings.Compare(strings.ToLower(a.Name)+a.ID, strings.ToLower(b.Name)+b.ID)
	})
	return out
}

// inSpace reports whether the room list of the selected space shows a room.
// Joined spaces are in the rail instead; invites to them show like rooms.
func (m model) inSpace(r matrix.Room) bool {
	if r.Space && !r.Invite {
		return false
	}
	return m.rs.space == "" || slices.Contains(r.Spaces, m.rs.space)
}

func (m model) railShown() bool { return m.layout().rail && len(m.spaces()) > 0 }

// checkSpace goes Home when the selected space is gone, and closes the info
// view of a room we left.
func (m *model) checkSpace() {
	gone := func(r matrix.Room) bool { return r.ID == m.rs.space }
	if m.rs.space != "" && !slices.ContainsFunc(m.spaces(), gone) {
		m.selectSpace("")
	}
	if m.focus == focusRail && !m.railShown() {
		m.focus = focusRooms
	}
	if m.rs.info != nil && m.roomByID(m.rs.info.room) == nil {
		m.rs.info = nil
	}
}

func (m *model) selectSpace(space string) {
	m.rs.space = space
	m.cursorRooms, m.roomsOffset = 0, 0
	if space != "" && m.client != nil {
		m.client.LoadAllRooms() // Its rooms may be outside the sliding window
	}
	m.fixRoomsOffset()
}

// moveSpace selects the previous or next entry of the rail, Home first.
func (m *model) moveSpace(delta int) {
	ids := []string{""}
	for _, s := range m.spaces() {
		ids = append(ids, s.ID)
	}
	i := clamp(slices.Index(ids, m.rs.space)+delta, 0, len(ids)-1)
	if ids[i] != m.rs.space {
		m.selectSpace(ids[i])
	}
}

// selectRoom puts the room list cursor on a room if the list shows it.
func (m *model) selectRoom(roomID string) {
	for i, r := range m.roomList() {
		if r.ID == roomID {
			m.cursorRooms = i
			return
		}
	}
}

var sectionNames = []string{"INVITES", "FAVOURITES", "DIRECT", "ROOMS", "LOW PRIORITY"}

// section is the index in sectionNames a room belongs to.
func section(r matrix.Room) int {
	switch {
	case r.Invite:
		return 0
	case r.Favourite:
		return 1
	case r.LowPriority:
		return 4
	case r.IsDirect:
		return 2
	}
	return 3
}

// roomRows lists the lines of the room list: a room index, or -1-section for
// a header. A single section needs no header.
func roomRows(rooms []matrix.Room) []int {
	var rows []int
	headers := len(rooms) > 0 && section(rooms[0]) != section(rooms[len(rooms)-1])
	for i, r := range rooms {
		if headers && (i == 0 || section(rooms[i-1]) != section(r)) {
			rows = append(rows, -1-section(r))
		}
		rows = append(rows, i)
	}
	return rows
}

// --- KEYS ---

func (m model) railKeys(key string) (tea.Model, tea.Cmd) {
	nav := config.AppConfig.Keybinds.Navigation
	switch {
	case keyMatches(key, nav.Up):
		m.moveSpace(-1)
	case keyMatches(key, nav.Down):
		m.moveSpace(1)
	case keyMatches(key, nav.Top):
		m.selectSpace("")
	case keyMatches(key, nav.Bottom):
		m.moveSpace(len(m.rooms))
	case keyMatches(key, nav.Select), keyMatches(key, config.AppConfig.Keybinds.Global.Back):
		m.focus = focusRooms
	}
	return m, nil
}

// targetRoom is the room that room actions apply to: the one on show in the
// info view, else the selected space, the selected room or the open room.
func (m model) targetRoom() *matrix.Room {
	switch {
	case m.rs.info != nil:
		return m.roomByID(m.rs.info.room)
	case m.focus == focusRail:
		return m.roomByID(m.rs.space)
	case m.focus == focusRooms:
		if rooms := m.roomList(); m.cursorRooms < len(rooms) {
			return &rooms[m.cursorRooms]
		}
		return nil
	}
	return m.openRoomData()
}

// roomActionKeys handles the keys that work from every pane. ok is false for
// other keys.
func (m model) roomActionKeys(key string) (tea.Model, tea.Cmd, bool) {
	kb := config.AppConfig.Keybinds.Rooms
	nav := config.AppConfig.Keybinds.Navigation
	s := &m.rs

	switch {
	case keyMatches(key, nav.PrevSpace):
		m.moveSpace(-1)
		return m, nil, true
	case keyMatches(key, nav.NextSpace):
		m.moveSpace(1)
		return m, nil, true
	case keyMatches(key, kb.JoinRoom):
		s.open(ropDirectory, s.space)
		s.input = newInput("> ")
		s.input.Placeholder = "words, server:name words, or #room:server"
		s.results, s.idx, s.searched, s.loading = nil, 0, "", true
		return m, tea.Batch(s.input.Focus(), directoryCmd(m.client, s.space, "")), true
	case keyMatches(key, kb.CreateRoom):
		s.open(ropCreate, s.space)
		s.create = matrix.NewRoom{Encrypted: true, Parent: s.space}
		s.row = rowName
		s.form = map[int]textinput.Model{
			rowName:  newInput(""),
			rowTopic: newInput(""),
			rowAlias: newInput("#"),
		}
		return m, s.focusRow(), true
	case keyMatches(key, kb.CreateDM):
		return m, s.ask(promptDM, "", ""), true
	}
	return m.targetKeys(key)
}

// targetKeys handles the actions on one room.
func (m model) targetKeys(key string) (tea.Model, tea.Cmd, bool) {
	kb := config.AppConfig.Keybinds.Rooms
	s := &m.rs
	actions := [][]string{kb.LeaveRoom, kb.RoomInfo, kb.ToggleFavourite, kb.ToggleLowPriority, kb.ToggleMute, kb.MarkRead, kb.MarkUnread, kb.Notifications}
	if !slices.ContainsFunc(actions, func(b []string) bool { return keyMatches(key, b) }) {
		return m, nil, false
	}
	target := m.targetRoom()
	if target == nil {
		return m, nil, true
	}
	room, client := *target, m.client
	if room.Invite {
		s.open(ropInvite, room.ID) // Accept or decline first
		return m, nil, true
	}

	switch {
	case keyMatches(key, kb.LeaveRoom):
		s.open(ropLeave, room.ID)
	case keyMatches(key, kb.Notifications):
		s.open(ropNotify, room.ID)
		s.idx = max(slices.Index(notifyLevels, room.Notify), 0)
	case keyMatches(key, kb.RoomInfo):
		if s.info != nil {
			s.info = nil
			return m, nil, true
		}
		s.info = &infoState{room: room.ID}
		return m, roomInfoCmd(client, room.ID), true
	case keyMatches(key, kb.ToggleFavourite):
		return m, tagCmd(client, room, matrix.TagFavourite, !room.Favourite), true
	case keyMatches(key, kb.ToggleLowPriority):
		return m, tagCmd(client, room, matrix.TagLowPriority, !room.LowPriority), true
	case keyMatches(key, kb.ToggleMute):
		mute, status := room.Notify != matrix.NotifyMuted, "unmuted "
		if mute {
			status = "muted "
		}
		return m, action(status+matrix.OneLine(room.Name), func(ctx context.Context) error { return client.SetMuted(ctx, room.ID, mute) }), true
	case keyMatches(key, kb.MarkRead):
		return m, action("marked as read", func(ctx context.Context) error { return client.MarkRoomRead(ctx, room.ID) }), true
	case keyMatches(key, kb.MarkUnread):
		return m, unreadCmd(client, room.ID, true, "marked as unread"), true
	}
	return m, nil, true
}

func unreadCmd(client *matrix.Client, roomID string, on bool, status string) tea.Cmd {
	return action(status, func(ctx context.Context) error { return client.SetUnread(ctx, roomID, on) })
}

func tagCmd(client *matrix.Client, room matrix.Room, tag string, on bool) tea.Cmd {
	return action("", func(ctx context.Context) error { return client.SetTag(ctx, room.ID, tag, on) })
}

// roomPopupKeys marks the result of an action with the popup that waits for
// it: a slash command or a closed popup may end first.
func (m model) roomPopupKeys(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.popupKeys(msg)
	from := next.rs.opened
	if cmd == nil || !next.rs.busy {
		return next, cmd
	}
	return next, func() tea.Msg {
		msg := cmd()
		if result, ok := msg.(roomResultMsg); ok {
			result.from = from
			return result
		}
		return msg
	}
}

func (m model) popupKeys(msg tea.Msg) (model, tea.Cmd) {
	s := &m.rs
	key, client, room := keyOf(msg), m.client, s.room
	if keyMatches(key, config.AppConfig.Keybinds.Global.Back) {
		s.open(ropNone, "") // A running action reports in the header
		return m, nil
	}
	if s.busy {
		return m, nil
	}

	switch s.popup {
	case ropInvite:
		switch key {
		case "y", "enter":
			s.busy = true
			return m, roomCmd("joined", func(ctx context.Context) (string, error) { return client.Join(ctx, room) })
		case "n":
			s.busy = true
			return m, memberCmd("invite declined", func(ctx context.Context) error { return client.Leave(ctx, room) })
		}

	case ropJoin:
		switch key {
		case "y", "enter":
			s.busy = true
			return m, joinCmd(client, room, s.via...)
		case "n":
			s.open(ropNone, "")
		}

	case ropLeave:
		switch key {
		case "y":
			s.busy = true
			return m, memberCmd("left the room", func(ctx context.Context) error { return client.Leave(ctx, room) })
		case "f":
			s.busy = true
			return m, memberCmd("left and forgot the room", func(ctx context.Context) error { return client.Forget(ctx, room) })
		case "n":
			s.open(ropNone, "")
		}

	case ropDirectory:
		return m, m.directoryKeys(msg)

	case ropCreate:
		return m, m.createKeys(msg)

	case ropNotify:
		return m, m.notifyKeys(key)

	case ropLinks:
		return m, m.linkKeys(key)

	case ropPoll:
		return m, m.pollKeys(key)

	case ropPinned:
		return m, m.pinnedKeys(key)

	case ropReactions:
		m.reactionKeys(key)

	case ropForward:
		return m, m.forwardKeys(msg)

	case ropForwardOK:
		switch key {
		case "y": // Not enter: it has just picked the room
			return m, m.forward()
		case "n":
			s.open(ropNone, "")
		}

	case ropRole:
		return m, m.roleKeys(key)

	case ropPrompt:
		if key == "enter" {
			return m, m.submitPrompt(strings.TrimSpace(s.input.Value()))
		}
		if key == "tab" && s.prompt == promptUpload {
			s.input.SetValue(completePath(s.input.Value()))
			s.input.CursorEnd()
			return m, nil
		}
		var cmd tea.Cmd
		s.input, cmd = s.input.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m *model) submitPrompt(value string) tea.Cmd {
	s := &m.rs
	client, room, user := m.client, s.room, s.user
	if s.prompt == promptDM || s.prompt == promptInvite {
		if !strings.HasPrefix(value, "@") || !strings.Contains(value, ":") {
			s.err = "Enter a full user ID, like @alice:example.org"
			return nil
		}
	}
	if s.prompt == promptUpload {
		if room != m.openRoom {
			s.open(ropNone, "") // Closed meanwhile
			return nil
		}
		file, err := m.pickFile(value)
		if err != nil {
			s.err = err.Error()
			return nil
		}
		return m.askCaption(file)
	}
	if s.prompt == promptCaption {
		file := s.file
		s.open(ropNone, "")
		s.file = outgoing{} // A pasted picture is large
		return m.upload(file, value)
	}
	if s.prompt == promptName && value == "" {
		s.err = "Enter a name"
		return nil
	}
	s.busy, s.err = true, ""
	switch s.prompt {
	case promptName:
		return memberCmd("room name changed", func(ctx context.Context) error { return client.SetName(ctx, room, value) })
	case promptTopic:
		return memberCmd("topic changed", func(ctx context.Context) error { return client.SetTopic(ctx, room, value) })
	case promptDM:
		return dmCmd(client, value)
	case promptInvite:
		return memberCmd("invited "+value, func(ctx context.Context) error { return client.Invite(ctx, room, value) })
	case promptDelete:
		return memberCmd("message deleted", func(ctx context.Context) error { return client.Redact(ctx, room, user, value) })
	case promptReport:
		return memberCmd("reported to the admins of your server", func(ctx context.Context) error { return client.Report(ctx, room, user, value) })
	case promptKick:
		return memberCmd("removed "+user, func(ctx context.Context) error { return client.Kick(ctx, room, user, value) })
	}
	return memberCmd("banned "+user, func(ctx context.Context) error { return client.Ban(ctx, room, user, value) })
}

// directoryKeys: enter joins an address, searches changed words, or joins
// the selected result.
func (m *model) directoryKeys(msg tea.Msg) tea.Cmd {
	s := &m.rs
	switch keyOf(msg) {
	case "up":
		s.idx = max(s.idx-1, 0)
	case "down":
		s.idx = clamp(s.idx+1, 0, len(s.results)-1)
	case "enter":
		value := strings.TrimSpace(s.input.Value())
		if strings.HasPrefix(value, "#") || strings.HasPrefix(value, "!") {
			s.busy, s.err = true, ""
			return joinCmd(m.client, value)
		}
		if s.loading && value == s.searched {
			return nil
		}
		if value != s.searched || len(s.results) == 0 { // Nothing found or an error: try again
			s.searched, s.loading, s.results, s.err = value, true, nil, ""
			return directoryCmd(m.client, s.room, value)
		}
		pick := s.results[s.idx]
		s.err, s.busy = "", !pick.Joined
		if pick.Joined {
			s.open(ropNone, "")
		}
		return m.openPublic(pick)
	default:
		var cmd tea.Cmd
		s.input, cmd = s.input.Update(msg)
		return cmd
	}
	return nil
}

// openPublic opens a room of the directory, after joining it when needed.
func (m *model) openPublic(pick matrix.PublicRoom) tea.Cmd {
	if pick.Joined {
		m.rs.openNext = pick.ID
		return m.openWhenSynced()
	}
	target := pick.ID
	if pick.Alias != "" && len(pick.Via) == 0 {
		target = pick.Alias // Knows its servers, a bare ID does not
	}
	return joinCmd(m.client, target, pick.Via...)
}

// createRows are the form rows that apply to the current choices.
func (s *roomState) createRows() []int {
	rows := []int{rowName, rowTopic, rowSpace, rowPublic}
	if s.create.Public {
		rows = append(rows, rowAlias)
	}
	if !s.create.Space {
		rows = append(rows, rowEncrypted)
	}
	return rows
}

func (s *roomState) focusRow() tea.Cmd {
	var cmd tea.Cmd
	form := make(map[int]textinput.Model, len(s.form))
	for row, in := range s.form {
		in.Blur()
		if row == s.row {
			cmd = in.Focus()
		}
		form[row] = in
	}
	s.form = form
	return cmd
}

func (m *model) createKeys(msg tea.Msg) tea.Cmd {
	s := &m.rs
	key, rows := keyOf(msg), s.createRows()
	at := slices.Index(rows, s.row)
	switch key {
	case "tab", "down":
		s.row = rows[(at+1)%len(rows)]
		return s.focusRow()
	case "shift+tab", "up":
		s.row = rows[(at-1+len(rows))%len(rows)]
		return s.focusRow()
	case "enter":
		n := s.create
		n.Name = strings.TrimSpace(s.form[rowName].Value())
		n.Topic = strings.TrimSpace(s.form[rowTopic].Value())
		alias, _, _ := strings.Cut(strings.TrimSpace(s.form[rowAlias].Value()), ":")
		n.Alias = strings.TrimPrefix(alias, "#")
		if n.Name == "" {
			s.err = "Enter a name"
			return nil
		}
		s.busy, s.err = true, ""
		client := m.client
		return roomCmd("created "+n.Name, func(ctx context.Context) (string, error) { return client.CreateRoom(ctx, n) })
	}
	if in, ok := s.form[s.row]; ok {
		in, cmd := in.Update(msg)
		s.form[s.row] = in
		return cmd
	}
	if key == "space" {
		switch s.row {
		case rowSpace:
			s.create.Space = !s.create.Space
		case rowPublic:
			s.create.Public = !s.create.Public
			s.create.Encrypted = !s.create.Public // Anyone can read a public room anyway
		case rowEncrypted:
			s.create.Encrypted = !s.create.Encrypted
		}
	}
	return nil
}

// infoKeys handles the room info view.
func (m model) infoKeys(key string) (tea.Model, tea.Cmd) {
	kb := config.AppConfig.Keybinds
	nav := kb.Navigation
	info := *m.rs.info
	m.rs.info = &info
	last := len(info.info.Members) - 1

	switch {
	case keyMatches(key, kb.Global.Back), keyMatches(key, kb.Global.Quit):
		m.rs.info = nil
		return m, nil
	case keyMatches(key, nav.Up):
		info.idx = max(info.idx-1, 0)
		return m, nil
	case keyMatches(key, nav.Down):
		info.idx = clamp(info.idx+1, 0, last)
		return m, nil
	case keyMatches(key, nav.GoHalfPageUp), keyMatches(key, nav.GoPageUp):
		info.idx = max(info.idx-10, 0)
		return m, nil
	case keyMatches(key, nav.GoHalfPageDown), keyMatches(key, nav.GoPageDown):
		info.idx = clamp(info.idx+10, 0, last)
		return m, nil
	case keyMatches(key, nav.Bottom):
		info.idx = max(last, 0)
		return m, nil
	case key == "i" && info.info.CanInvite:
		return m, m.rs.ask(promptInvite, info.room, "")
	case key == "r" && info.info.CanName, key == "t" && info.info.CanTopic:
		room := m.roomByID(info.room)
		if room == nil {
			return m, nil
		}
		prompt, value := promptTopic, room.Topic
		if key == "r" {
			if prompt, value = promptName, room.Name; !info.info.Named {
				value = ""
			}
		}
		cmd := m.rs.ask(prompt, info.room, "")
		m.rs.input.SetValue(value)
		m.rs.input.CursorEnd()
		return m, cmd
	}

	if info.idx <= last {
		mem := info.info.Members[info.idx]
		client, room := m.client, info.room
		other := mem.ID != client.UserID()
		switch {
		case key == "d" && other && mem.Membership != "ban":
			m.status = ""
			return m, dmCmd(client, mem.ID)
		case key == "v" && other:
			return m, m.verifyUser(mem.ID, room)
		case key == "g" && other:
			on := !mem.Ignored
			return m, memberCmd(ignoreStatus(mem.ID, on), func(ctx context.Context) error { return client.SetIgnored(ctx, mem.ID, on) })
		case key == "x" && canKick(info.info, mem) && other:
			return m, m.rs.ask(promptKick, room, mem.ID)
		case key == "b" && canBan(info.info, mem) && other:
			if mem.Membership == "ban" {
				return m, memberCmd("unbanned "+mem.ID, func(ctx context.Context) error { return client.Unban(ctx, room, mem.ID) })
			}
			return m, m.rs.ask(promptBan, room, mem.ID)
		case key == "p" && canRole(info.info, mem) && other:
			m.rs.askRole(info, mem)
			return m, nil
		}
	}
	next, cmd, _ := m.targetKeys(key)
	return next, cmd
}

func canKick(info matrix.RoomInfo, mem matrix.Member) bool {
	return info.CanKick && mem.Power < info.MyPower && mem.Membership != "ban"
}

func canBan(info matrix.RoomInfo, mem matrix.Member) bool {
	return info.CanBan && mem.Power < info.MyPower && (mem.Membership != "ban" || info.CanKick) // Unban needs both
}

func canRole(info matrix.RoomInfo, mem matrix.Member) bool {
	return info.CanRole && mem.Power < info.MyPower && mem.Membership != "ban"
}

// askRole offers the roles that we may give a member.
func (s *roomState) askRole(info infoState, mem matrix.Member) {
	s.open(ropRole, info.room)
	s.user, s.roles = mem.ID, nil
	for _, power := range []int{info.info.DefaultPower, 50, 100} {
		if power <= info.info.MyPower && !slices.Contains(s.roles, power) {
			s.roles = append(s.roles, power)
		}
	}
	s.idx = max(slices.Index(s.roles, mem.Power), 0)
}

func (m *model) roleKeys(key string) tea.Cmd {
	s := &m.rs
	nav := config.AppConfig.Keybinds.Navigation
	switch {
	case keyMatches(key, nav.Up):
		s.idx = max(s.idx-1, 0)
	case keyMatches(key, nav.Down):
		s.idx = clamp(s.idx+1, 0, len(s.roles)-1)
	case keyMatches(key, nav.Select) && s.idx < len(s.roles):
		client, room, user, power := m.client, s.room, s.user, s.roles[s.idx]
		s.busy, s.err = true, ""
		return memberCmd("role of "+user+" changed", func(ctx context.Context) error { return client.SetRole(ctx, room, user, power) })
	}
	return nil
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}
