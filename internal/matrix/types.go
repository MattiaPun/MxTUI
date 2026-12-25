package matrix

import "time"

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
	Notify      string // NotifyMentions, NotifyMuted or empty for the default
	Inviter     string // User ID of who invited us
}

type MessageKind int

const (
	KindText MessageKind = iota
	KindNotice
	KindEmote
	KindMedia
	KindState // membership, topic, name changes
	KindEncrypted
	KindRedacted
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
}

// Reaction aggregates the m.annotation events with one key.
type Reaction struct {
	Key    string
	Events map[string]string // Reaction event ID -> sender
}

type Member struct {
	ID   string
	Name string

	// Only set by RoomInfo
	Membership string // join, invite, knock or ban
	Power      int    // math.MaxInt for a creator of a version 12 room
	Verified   bool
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
	Mode    string
	Err     string
}
