package ui

import (
	"context"

	"github.com/MattiaPun/MxTUI/internal/config"
	"github.com/MattiaPun/MxTUI/internal/matrix"
	"time"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
)

// --- MODEL ---
type model struct {
	send   func(tea.Msg)
	client *matrix.Client

	// Sync state
	rooms    []matrix.Room
	openRoom string
	syncMode string
	syncErr  string

	// Navigation state
	focus       int
	cursorRooms int
	roomsOffset int

	// The room, or a thread in it: the active one and the other one
	pane
	other         pane
	inThread      bool // The active pane is the thread
	threadRoot    string
	threadLoading bool
	revealed      map[string]bool // Messages whose spoilers show

	art    *artStore
	bodies map[bodyKey][]string // Cache of bodyLines

	// Back-pagination
	paginating bool
	atStart    map[string]bool

	// Window dimensions
	width  int
	height int

	viewMode int
	status   string // Last error shown in the timeline header

	// Login state
	loginInputs   []textinput.Model
	loginFocus    int
	loginType     int
	loginErr      string
	loading       bool // Logging in or out
	browser       browserLogin
	browserCancel context.CancelFunc

	// Input state
	lastKey string

	// Composer
	composer   textarea.Model
	draft      // What the text in the composer is for, see drafts.go
	drafts     map[place]draft
	completion completion

	// Emoji list above the composer, see emoji.go
	emojiPick   int
	emojiClosed int       // esc closed it for the ":name" that starts here, plus one; 0 for none
	typingSent  time.Time // Last typing notification, zero when not typing

	readSent map[string]string
	readAt   int64 // Messages of the open room after this time are new, see newLine; 0 for none

	// Popups
	confirmDelete string // Event ID waiting for confirmation
	reacting      bool
	reactTarget   string
	reactInput    textinput.Model
	recentEmoji   []string

	// Room filter
	filtering bool
	filter    textinput.Model

	// View states
	showHelp      bool
	confirmLogout bool
	helpScroll    int

	e2ee e2eeState // Encryption status and popups, see e2ee.go
	rs   roomState // Spaces, room popups and the room info view, see rooms.go

	blurred  bool     // The terminal lost the focus
	undo     []string // Earlier texts of the composer
	undoKind string   // Kind of the last change, see remember

	quiet  bool        // Notifications are off for this session
	search searchState // Results that replace the room list, see search.go
	jump   jumpState   // Message to show once its history is loaded, see jump.go
}
type loginResultMsg struct {
	acc   config.Account
	err   error
	login browserLogin // The one that ended, nil for a password
}

// browserLogin is a login finished in a browser: OAuth device code or SSO.
type browserLogin interface {
	URL() string
	Code() string // Empty for SSO
	Wait(ctx context.Context) (config.Account, error)
}

type browserStartedMsg struct {
	login browserLogin
	err   error
}

type paginateResultMsg struct {
	roomID string
	more   bool
	err    error
}

type logoutResultMsg struct {
	err error
}

// actionResultMsg ends a fire-and-forget action: an error, or a status line.
type actionResultMsg struct {
	status string
	err    error

	unsent *draft // Failed send, and where it belongs
	to     place

	unread, unreadID string // Failed read marker: its room and event
}
