package ui

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/MattiaPun/MxTUI/internal/config"
	"github.com/MattiaPun/MxTUI/internal/matrix"
)

var commands = []string{"/avatar", "/dm", "/html", "/ignore", "/invite", "/join", "/leave", "/lenny", "/me", "/nick", "/plain", "/poll", "/react", "/roomname", "/shrug", "/spoiler", "/tableflip", "/topic", "/unflip", "/unignore", "/upload"}

// Commands that send a face, after the text typed with them.
var faces = map[string]string{
	"shrug":     `¯\_(ツ)_/¯`,
	"tableflip": `(╯°□°)╯︵ ┻━┻`,
	"unflip":    `┬─┬ノ( º _ ºノ)`,
	"lenny":     `( ͡° ͜ʖ ͡°)`,
}

// Refresh our typing notification this often while the user types.
const typingRefresh = matrix.TypingTimeout * 2 / 3

func newComposer() textarea.Model {
	ta := textarea.New()
	ta.Prompt = "> "
	ta.ShowLineNumbers = false
	ta.CharLimit = 0
	ta.DynamicHeight = true // Grows with the wrapped text
	ta.MaxHeight = composerMaxRows
	ta.MaxContentHeight = math.MaxInt32 // Or MaxHeight would limit the text itself
	ta.SetStyles(composerStyles())
	ta.KeyMap.InsertNewline.SetEnabled(false) // Our own newline binding inserts it
	return ta
}

func composerStyles() textarea.Styles {
	st := textarea.DefaultDarkStyles()
	st.Focused = textarea.StyleState{Placeholder: subtleStyle, Prompt: cursorFocusedStyle}
	st.Blurred = textarea.StyleState{Placeholder: subtleStyle}
	st.Cursor.Color = lipgloss.NoColor{}
	return st
}

// newInput draws in the text color of the terminal: the light grey that
// bubbles picks does not show on a light background.
func newInput(prompt string) textinput.Model {
	in := textinput.New()
	in.Prompt = prompt
	st := in.Styles()
	st.Focused.Prompt, st.Blurred.Prompt = lipgloss.NewStyle(), lipgloss.NewStyle()
	st.Focused.Text, st.Blurred.Text = lipgloss.NewStyle(), lipgloss.NewStyle()
	st.Cursor.Color = lipgloss.NoColor{}
	in.SetStyles(st)
	return in
}

func (m *model) focusComposer() tea.Cmd {
	if m.openRoom == "" {
		return nil
	}
	if room := m.openRoomData(); moved(room) {
		return m.followUpgrade(*room)
	}
	m.focus = focusComposer
	return m.composer.Focus()
}

func (m *model) leaveComposer() {
	m.composer.Blur()
	m.focus = focusTimeline
}

// cycleFromComposer moves on to another pane and keeps the draft.
func (m *model) cycleFromComposer(delta int) tea.Cmd {
	stop := m.stopTyping()
	m.composer.Blur()
	return tea.Batch(stop, m.cycleFocus(delta))
}

func (m model) composerKeys(msg tea.Msg) (tea.Model, tea.Cmd) {
	key := keyOf(msg)
	kb := config.AppConfig.Keybinds.Composer
	global := config.AppConfig.Keybinds.Global
	letter := utf8.RuneCountInString(key) == 1 // Text here, whatever it is bound to

	if m.openRoom == "" {
		m.leaveComposer()
		return m, nil
	}
	if !m.composer.Focused() {
		m.composer.Focus() // Reached with tab
	}

	if !keyMatches(key, kb.Complete) {
		m.completion = completion{} // Any other key ends the tab cycle
	}

	if keyMatches(key, kb.Undo) {
		if n := len(m.undo); n > 0 {
			m.composer.SetValue(m.undo[n-1])
			m.undo, m.undoKind = m.undo[:n-1], ""
		}
		return m, m.typing()
	}
	before := m.composer.Value()

	start, _, ok := m.emojiWord()
	if !ok {
		m.emojiClosed = 0 // A name typed here again gets the list
	}
	list := m.suggestions()
	pick := m.emojiPick
	m.emojiPick = 0 // Any other key goes back to the best match

	switch {
	case len(list) > 0 && keyMatches(key, kb.Cancel):
		m.emojiClosed = start + 1
	case len(list) > 0 && keyMatches(key, kb.SuggestUp):
		m.emojiPick = (pick + len(list) - 1) % len(list)
	case len(list) > 0 && keyMatches(key, kb.SuggestDown):
		m.emojiPick = (pick + 1) % len(list)
	case len(list) > 0 && (keyMatches(key, kb.Send) || keyMatches(key, kb.Complete)):
		m.insertEmoji(list[min(pick, len(list)-1)])
		return m, m.typing()
	case keyMatches(key, kb.Cancel):
		if m.editing != "" {
			m.nextDraft()
		} else {
			m.replyTo = ""
		}
		m.leaveComposer()
		return m, m.stopTyping()
	case keyMatches(key, kb.Send):
		return m.submit()
	case keyMatches(key, kb.Newline):
		m.remember(before, "")
		m.composer.InsertString("\n")
	case keyMatches(key, kb.Complete) && m.complete():
		if m.composer.Value() != before {
			m.remember(before, "")
		}
	case !letter && keyMatches(key, global.CycleFocusNext):
		return m, m.cycleFromComposer(1)
	case !letter && keyMatches(key, global.CycleFocusPrev):
		return m, m.cycleFromComposer(-1)
	case keyMatches(key, kb.ExternalEditor):
		cmd, err := editorCmd(m.openRoom, m.composer.Value())
		if err != nil {
			m.status = "editor: " + err.Error()
		}
		return m, tea.Batch(cmd, m.stopTyping())
	case !letter && keyMatches(key, config.AppConfig.Keybinds.Messages.PasteImage):
		return m, m.pasteImageCmd()
	default:
		var cmd tea.Cmd
		m.composer, cmd = m.composer.Update(msg)
		if after := m.composer.Value(); after != before {
			kind := "" // A paste or a cut of its own
			switch {
			case letter || key == "space":
				kind = "type"
			case key == "backspace":
				kind = "erase"
			}
			if key == "space" {
				m.undoKind = "" // Undo goes word by word
			}
			m.remember(before, kind)
			if key == ":" {
				m.expandEmoji()
			}
		}
		return m, tea.Batch(cmd, m.typing())
	}
	return m, nil
}

// remember keeps the text before a change for undo. Changes of the same kind
// in a row are one step; kind "" is always a step of its own.
// ponytail: whole copies and the cursor goes to the end, store positions if missed.
func (m *model) remember(text, kind string) {
	if kind == "" || kind != m.undoKind {
		m.undo = append(m.undo, text)
	}
	m.undoKind = kind
}

// typing tells the room we type, at most once per refresh interval.
func (m *model) typing() tea.Cmd {
	if !config.AppConfig.App.SendTyping || m.client == nil {
		return nil
	}
	if strings.TrimSpace(m.composer.Value()) == "" || strings.HasPrefix(m.composer.Value(), "/") {
		return m.stopTyping()
	}
	if time.Since(m.typingSent) < typingRefresh {
		return nil
	}
	m.typingSent = time.Now()
	return typingCmd(m.client, m.openRoom, true)
}

func (m *model) stopTyping() tea.Cmd {
	if m.typingSent.IsZero() || m.client == nil {
		return nil
	}
	m.typingSent = time.Time{}
	return typingCmd(m.client, m.openRoom, false)
}

// submit sends the composer text or runs its slash command.
func (m model) submit() (tea.Model, tea.Cmd) {
	text := m.composer.Value()
	if strings.TrimSpace(text) == "" {
		return m, nil
	}
	stop := m.stopTyping()

	draft := matrix.Draft{Text: text}
	name, args, isCmd := parseCommand(text)
	if isCmd {
		d, cmd, errText := m.runCommand(name, args)
		if errText != "" {
			m.status = errText
			return m, stop // Keep the text to fix it
		}
		if d == nil {
			if m.editing != "" || m.replyTo == "" {
				m.nextDraft() // The command took the place of the edited text
			} else {
				m.composer.Reset()
			}
			return m, tea.Batch(stop, cmd)
		}
		draft = *d
	} else if strings.HasPrefix(text, "//") {
		draft.Text = text[1:] // Escaped slash
	}

	draft.ReplyTo, draft.Thread = m.replyTo, m.activeThread()
	if m.editing != "" {
		draft.EditOf, draft.ReplyTo, draft.Thread, draft.Emote = m.editing, "", "", m.editEmote
	}
	sent := m.currentDraft()
	if sent.txn == "" || sent.tried != text {
		sent.txn, sent.tried = m.client.NewTxn(), text
	}
	draft.Txn = sent.txn
	send := sendCmd(m.client, m.place(), draft, sent)
	m.nextDraft()
	m.cursorMsg, m.scroll = "", 0 // Jump to the newest message
	m.answered()
	return m, tea.Batch(stop, send)
}

// parseCommand splits "/name args". "//text" is an escaped slash, not a command.
func parseCommand(text string) (name, args string, ok bool) {
	if !strings.HasPrefix(text, "/") || strings.HasPrefix(text, "//") {
		return "", "", false
	}
	rest := text[1:]
	i := strings.IndexAny(rest, " \n")
	if i < 0 {
		return strings.ToLower(rest), "", true
	}
	return strings.ToLower(rest[:i]), strings.TrimSpace(rest[i+1:]), true
}

// runCommand returns a draft to send, or a command to run, or an error text.
func (m *model) runCommand(name, args string) (*matrix.Draft, tea.Cmd, string) {
	needArgs := map[string]string{
		"join": "<#alias or !id>", "invite": "<@user:server>", "nick": "<name>", "dm": "<@user:server>",
		"react": "<emoji>", "me": "<action>", "plain": "<text>", "html": "<html>",
		"upload": "<path>", "roomname": "<name>", "spoiler": "<text>", "avatar": "<path>",
		"poll": pollUsage,
	}
	if usage, ok := needArgs[name]; ok && args == "" {
		return nil, nil, fmt.Sprintf("usage: /%s %s", name, usage)
	}

	room := m.openRoom
	switch name {
	case "me":
		return &matrix.Draft{Text: args, Emote: true}, nil, ""
	case "shrug", "tableflip", "unflip", "lenny":
		return &matrix.Draft{Text: strings.TrimSpace(faces[name] + " " + args), Format: matrix.FormatPlain}, nil, ""
	case "spoiler":
		return &matrix.Draft{Text: args, Format: matrix.FormatSpoiler}, nil, ""
	case "poll":
		if m.editing != "" {
			return nil, nil, "a message cannot become a poll"
		}
		poll, errText := parsePoll(args)
		if errText != "" {
			return nil, nil, errText
		}
		return &matrix.Draft{Poll: poll}, nil, ""
	case "plain":
		return &matrix.Draft{Text: args, Format: matrix.FormatPlain}, nil, ""
	case "html":
		return &matrix.Draft{Text: args, Format: matrix.FormatHTML}, nil, ""
	case "join":
		return nil, joinCmd(m.client, args), ""
	case "leave":
		return nil, leaveCmd(m.client, room), ""
	case "invite":
		return nil, inviteCmd(m.client, room, args), ""
	case "ignore", "unignore":
		if args == "" {
			who := "nobody"
			if users := m.client.Ignored(); len(users) > 0 {
				who = strings.Join(users, ", ")
			}
			m.status = "you ignore " + who
			return nil, nil, ""
		}
		return nil, ignoreCmd(m.client, args, name == "ignore"), ""
	case "nick":
		return nil, nickCmd(m.client, args), ""
	case "topic":
		return nil, topicCmd(m.client, room, args), ""
	case "roomname":
		return nil, nameCmd(m.client, room, matrix.OneLine(args)), ""
	case "dm":
		return nil, dmCmd(m.client, args), ""
	case "upload":
		file, err := m.pickFile(args)
		if err != nil {
			return nil, nil, err.Error()
		}
		return nil, m.upload(file, ""), ""
	case "avatar":
		file, err := m.pickFile(args)
		if err != nil {
			return nil, nil, err.Error()
		}
		m.status = "uploading " + file.name + "..."
		return nil, avatarCmd(m.client, file.path), ""
	case "react":
		target := m.selectedMessage()
		if target == nil || !canRelate(target) {
			return nil, nil, "no message to react to"
		}
		return nil, reactCmd(m.client, room, target.ID, shortcodeToEmoji(args)), ""
	}
	return nil, nil, "unknown command /" + name
}

// completion cycles through the candidates for the word before the cursor
// while tab is pressed again and again.
type completion struct {
	prefix, suffix string // The text around the word
	options        []string
	idx            int
}

// complete replaces the word before the cursor with the next candidate and
// leaves the cursor after it. It is false when that word is plain text, so the
// key is free for something else.
func (m *model) complete() bool {
	if m.completion.options == nil {
		value := m.composer.Value()
		cur := cursorIndex(m.composer)
		start := strings.LastIndexAny(value[:cur], " \n") + 1
		if start == cur || !strings.ContainsRune("/@#:", rune(value[start])) {
			return false
		}
		var members []matrix.Member
		if m.client != nil {
			members = m.client.Members(m.openRoom)
		}
		options := completions(value[start:cur], start == 0, members, m.rooms)
		if len(options) == 0 {
			return true
		}
		m.completion = completion{prefix: value[:start], suffix: value[cur:], options: options, idx: -1}
	}
	m.completion.idx = (m.completion.idx + 1) % len(m.completion.options)
	head := m.completion.prefix + m.completion.options[m.completion.idx]
	if !strings.HasPrefix(m.completion.suffix, " ") && !strings.HasPrefix(m.completion.suffix, "\n") {
		head += " "
	}
	m.setText(head, m.completion.suffix)
	return true
}

// setText fills the composer and puts the cursor between head and suffix.
func (m *model) setText(head, suffix string) {
	m.composer.SetValue(head)
	row, col := m.composer.Line(), utf8.RuneCountInString(head[strings.LastIndex(head, "\n")+1:])
	m.composer.InsertString(suffix)
	for m.composer.Line() > row {
		m.composer.CursorUp()
	}
	m.composer.SetCursorColumn(col)
}

// expandEmoji turns the ":name:" just typed into its emoji. Text stuck to a
// word ("10:100:") and code between backticks stay as they are.
func (m *model) expandEmoji() {
	value := m.composer.Value()
	cur := cursorIndex(m.composer)
	head := value[:cur]
	start := strings.LastIndexByte(head[:max(len(head)-1, 0)], ':')
	if start < 0 || strings.Count(head, "`")%2 == 1 {
		return
	}
	if r, _ := utf8.DecodeLastRuneInString(head[:start]); unicode.IsLetter(r) || unicode.IsDigit(r) {
		return
	}
	emoji := shortcodeToEmoji(head[start:])
	if emoji == head[start:] || emoji != strings.TrimSpace(emoji) {
		return
	}
	m.remember(value, "") // Undo brings the name back
	m.setText(head[:start]+emoji, value[cur:])
}

// cursorIndex is the byte offset of the cursor in the textarea's value.
func cursorIndex(ta textarea.Model) int {
	lines := strings.Split(ta.Value(), "\n")
	i := 0
	for _, l := range lines[:ta.Line()] {
		i += len(l) + 1
	}
	li := ta.LineInfo()
	return i + len(string([]rune(lines[ta.Line()])[:li.StartColumn+li.ColumnOffset]))
}

// completions lists what a word can complete to: slash commands at the
// start, @user IDs, #room aliases and :emoji: shortcodes.
func completions(word string, first bool, members []matrix.Member, rooms []matrix.Room) []string {
	if len(word) < 1 {
		return nil
	}
	lower := strings.ToLower(word)
	var out []string
	switch word[0] {
	case '/':
		if first {
			for _, c := range commands {
				if strings.HasPrefix(c, lower) {
					out = append(out, c)
				}
			}
		}
	case '@':
		for _, mem := range members {
			if strings.HasPrefix(strings.ToLower(mem.ID), lower) || strings.HasPrefix(strings.ToLower(mem.Name), lower[1:]) {
				out = append(out, mem.ID)
			}
		}
	case '#':
		for _, r := range rooms {
			if r.Alias != "" && strings.HasPrefix(strings.ToLower(r.Alias), lower) {
				out = append(out, r.Alias)
			}
		}
	case ':':
		if len(word) < 2 {
			return nil
		}
		for _, code := range shortcodes {
			if strings.Contains(code, "skin_tone") && !strings.Contains(lower, "skin") {
				continue // Or tab would go through every tone
			}
			// Once, also when two of its names match
			if e := emojiShortcodes[code]; strings.HasPrefix(":"+code+":", lower) && !slices.Contains(out, e) {
				out = append(out, e)
			}
		}
		return out
	}
	sort.Strings(out)
	return out
}
