package matrix

import (
	"encoding/json"
	"time"
)

// Flat structs the UI renders. No mautrix types cross into the ui package.

type Room struct {
	ID         string
	Name       string
	Topic      string
	Alias      string
	Unread     int
	Highlight  int
	IsDirect   bool
	Encrypted  bool
	Invite     bool
	Order      int64 // Higher is more recent
	MemberSize int
	Typing     []string // Names of others typing now

	Space       bool     // A space, not a room to talk in
	Spaces      []string // IDs of the joined spaces that contain it
	Favourite   bool
	LowPriority bool
	Notify      string   // NotifyMentions, NotifyMuted or empty for the default
	Pinned      []string // Event IDs, only complete for rooms that were opened
	Inviter     string   // User ID of who invited us
	Avatar      string   // mxc URL of the room, or of the partner in a direct chat
	Presence    string   // Of the partner in a direct chat, empty when unknown

	Marked         bool   // The user marked it as unread
	Replacement    string // Room ID this one was upgraded to, empty for most
	ReplacementVia string // Server to join it through
}

// HasUnread reports whether the room wants to be looked at.
func (r Room) HasUnread() bool { return r.Unread > 0 || r.Highlight > 0 || r.Marked }

type MessageKind int

const (
	KindText MessageKind = iota
	KindNotice
	KindEmote
	KindMedia
	KindState // membership, topic, name changes
	KindEncrypted
	KindRedacted
	KindPoll // New kinds go last: the state file has the numbers
)

type Message struct {
	ID         string
	Sender     string
	SenderName string
	Time       time.Time
	Kind       MessageKind
	Body       string
	Edited     bool
	EditedAt   time.Time  // Time of the shown edit: an older one must not replace it
	ReplyTo    string     // Event ID this message replies to
	Pills      []string   // Mention texts (display names) from formatted_body
	Reactions  []Reaction // First seen first
	Pending    bool       // Local echo, not confirmed by the server yet
	SeenBy     []string   // Names whose read receipt is on this message (last message only)
	Shield     Shield
	DeviceID   string // Sender device of a decrypted message, to refresh its shield
	HTML       string // formatted_body as sent: only internal/format may show it
	Media      *Media // Attachment, never changed once set
	Poll       *Poll  `json:",omitempty"` // Set for KindPoll
	Avatar     string // mxc URL of the sender, set by Timeline

	ThreadRoot   string   // Event ID of the thread this message is in
	ThreadCount  int      // Replies in the thread below this message
	ThreadLast   *Message // Newest of them, if known
	ThreadLatest string   // Newest reply that the count of the server includes, event ID
	ThreadNote   bool     // The newest reply of a thread, shown as a pointer in the room
}

// Media is an attachment.
type Media struct {
	Type      string // image, video, audio, file or sticker
	Name      string
	Caption   string
	Mime      string
	Size      int64 // Bytes, 0 when unknown
	Width     int
	Height    int
	Duration  time.Duration
	URL       string          // mxc URL, empty while uploading
	File      json.RawMessage `json:",omitempty"` // Decryption keys, for encrypted rooms
	Thumb     string          `json:",omitempty"` // Thumbnail the sender made
	ThumbFile json.RawMessage `json:",omitempty"`
}

// Notice is a message or invite the push rules want the user to know about.
type Notice struct {
	RoomID    string
	RoomName  string
	Direct    bool
	Highlight bool
	Msg       Message // For an invite only the sender and the body are set
}

// Reaction aggregates the m.annotation events with one key.
type Reaction struct {
	Key    string
	Events map[string]string // Reaction event ID -> sender
}

type Member struct {
	ID   string
	Name string

	Avatar string // mxc URL

	// Only set by RoomInfo
	Membership string // join, invite, knock or ban
	Power      int    // math.MaxInt for a creator of a version 12 room
	Verified   bool
	Ignored    bool
}

// Shield is the per-message encryption marker.
type Shield int

const (
	ShieldNone        Shield = iota // Plaintext room, or a device its owner signed
	ShieldVerified                  // Sent by a device of a verified user
	ShieldUnverified                // Sent by an unknown or unsigned device
	ShieldUnencrypted               // Plaintext in an encrypted room
)

// Sync modes shown in the timeline header.
const (
	ModeConnecting = "connecting"
	ModeSliding    = "sliding sync"
	ModeV2         = "sync v2"
	ModeOffline    = "offline"
)

// UpdateMsg is sent to the UI after every processed sync batch.
type UpdateMsg struct {
	Rooms   []Room
	Changed map[string]bool // Rooms whose timeline changed
	Gaps    map[string]bool // Rooms that lost their buffer to a sync gap: history and an open thread must load again
	Mode    string
	Err     string
	Notices []Notice
}
