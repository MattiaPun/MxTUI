package matrix

import (
	"cmp"
	"context"
	"fmt"
	"html"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/MattiaPun/MxTUI/internal/config"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/format"
	"maunium.net/go/mautrix/id"
)

// Format picks how a draft becomes a message body.
type Format int

const (
	FormatMarkdown Format = iota // Markdown when enabled in the config
	FormatPlain
	FormatHTML
	FormatSpoiler // Hidden until the reader reveals it
)

// Draft is a message to send. Everything goes through SendMessageEvent, so
// encrypted rooms get encrypted events once crypto is wired up.
type Draft struct {
	Text    string
	Format  Format
	Emote   bool
	ReplyTo string // Event ID
	Thread  string // Event ID of the thread root
	EditOf  string // Event ID of the own message to replace
	Txn     string // From NewTxn; the same one again does not send twice
	// A new poll: the question, then the answers. Text and Format are unused.
	Poll []string
}

const spoilerOpen, spoilerClose = "<span data-mx-spoiler>", "</span>"

// SpoilerText is the hidden text of a message that is one spoiler as a whole,
// as sent with FormatSpoiler. An edit needs it: the plain body lacks it.
func SpoilerText(formatted string) (string, bool) {
	rest, open := strings.CutPrefix(formatted, spoilerOpen)
	rest, closed := strings.CutSuffix(rest, spoilerClose)
	if !open || !closed || strings.Contains(strings.ReplaceAll(rest, "<br>", ""), "<") {
		return "", false
	}
	return html.UnescapeString(strings.ReplaceAll(rest, "<br>", "\n")), true
}

// NewTxn makes a transaction ID for a Draft.
func (c *Client) NewTxn() string { return c.cli.TxnID() }

// A user ID at the start or after whitespace. The server part stops at
// characters that cannot be in a server name.
var mentionRe = regexp.MustCompile(`(^|\s)(@[a-zA-Z0-9._=\-/+]+:[a-zA-Z0-9.\-]+(?::\d+)?)`)

// renderDraft builds the event content. Markdown turns user IDs into pills.
func (c *Client) renderDraft(roomID id.RoomID, d Draft) event.MessageEventContent {
	switch d.Format {
	case FormatPlain:
		return format.TextToContent(d.Text)
	case FormatHTML:
		return format.HTMLToContent(d.Text)
	case FormatSpoiler:
		// The plain body shows in notifications and simple clients: no text there
		content := format.TextToContent("[spoiler]")
		content.Format = event.FormatHTML
		content.FormattedBody = spoilerOpen + strings.ReplaceAll(html.EscapeString(d.Text), "\n", "<br>") + spoilerClose
		return content
	}
	if !config.AppConfig.App.Markdown {
		return format.TextToContent(d.Text)
	}
	c.mu.Lock()
	r := c.rooms[roomID]
	text := mentionRe.ReplaceAllStringFunc(d.Text, func(s string) string {
		trimmed := strings.TrimLeft(s, " \t\n")
		uid := id.UserID(strings.TrimRight(trimmed, "."))
		name := uid.String()
		if r != nil {
			name = r.displayName(uid)
		}
		return s[:len(s)-len(trimmed)] + format.MarkdownMentionWithName(name, uid) + trimmed[len(uid):]
	})
	c.mu.Unlock()
	return format.RenderMarkdown(text, true, false)
}

// Send sends a message, a reply or an edit. New messages show at once as a
// local echo that the server's event replaces.
func (c *Client) Send(ctx context.Context, roomID string, d Draft) error {
	rid := id.RoomID(roomID)
	txn := cmp.Or(d.Txn, c.NewTxn())
	req, err := c.sendRequest(rid, txn)
	if err != nil {
		return err
	}
	if len(d.Poll) > 0 {
		return c.sendPoll(ctx, rid, d, txn, req)
	}
	content := c.renderDraft(rid, d)
	if d.Emote {
		content.MsgType = event.MsgEmote
	}
	if d.EditOf != "" {
		content.SetEdit(id.EventID(d.EditOf))
		_, err := c.cli.SendMessageEvent(ctx, rid, event.EventMessage, &content, req)
		return err
	}
	c.relate(rid, &content, d)

	msg := Message{ID: txn, Sender: c.cli.UserID.String(), Time: time.Now(), ReplyTo: d.ReplyTo, ThreadRoot: d.Thread, Pending: true}
	fillContent(&msg, &content)
	return c.sendEchoed(ctx, rid, event.EventMessage, &content, msg, req)
}

// sendEchoed shows msg as a local echo while its content is sent. req is
// from sendRequest, and msg.ID is its transaction ID.
func (c *Client) sendEchoed(ctx context.Context, rid id.RoomID, evtType event.Type, content any, msg Message, req mautrix.ReqSendEvent) error {
	c.echo(rid, msg)
	resp, err := c.cli.SendMessageEvent(ctx, rid, evtType, content, req)
	var eventID string
	if err == nil {
		eventID = resp.EventID.String()
	}
	c.confirmEcho(rid, msg.ID, eventID)
	return err
}

// relate makes the content a reply, a thread message, or both.
func (c *Client) relate(roomID id.RoomID, content *event.MessageEventContent, d Draft) {
	if d.ReplyTo == "" && d.Thread == "" {
		return
	}
	content.RelatesTo = &event.RelatesTo{}
	if d.ReplyTo != "" {
		content.RelatesTo.SetReplyTo(id.EventID(d.ReplyTo))
		if sender := c.senderOf(roomID, d.ReplyTo); sender != "" && sender != c.cli.UserID {
			if content.Mentions == nil {
				content.Mentions = &event.Mentions{}
			}
			content.Mentions.Add(sender)
		}
	}
	if d.Thread != "" {
		// Clients without threads show it as a reply to the newest message in it
		content.RelatesTo.SetThread(id.EventID(d.Thread), id.EventID(c.lastInThread(roomID, d.Thread)))
	}
}

// sendRequest refuses to send into an encrypted room before crypto runs:
// SendMessageEvent sends plaintext while cli.Crypto is nil. startCrypto sets
// cli.Crypto under c.mu, so a send that saw c.crypto may read it; one that
// did not must not touch it (DontEncrypt).
func (c *Client) sendRequest(roomID id.RoomID, txn string) (mautrix.ReqSendEvent, error) {
	c.mu.Lock()
	req := mautrix.ReqSendEvent{TransactionID: txn, DontEncrypt: c.crypto == nil}
	r, ok := c.rooms[roomID]
	encrypted := ok && r.Encrypted
	c.mu.Unlock()
	if !encrypted {
		return req, nil
	}
	if req.DontEncrypt {
		return req, errNoCrypto
	}
	// mautrix encrypts only if its own state store knows the room is
	// encrypted; never let the two disagree into a plaintext send.
	if known, err := c.cli.StateStore.IsEncrypted(context.Background(), roomID); err != nil || !known {
		return req, errNoCrypto
	}
	return req, nil
}

func (c *Client) senderOf(roomID id.RoomID, eventID string) id.UserID {
	c.mu.Lock()
	defer c.mu.Unlock()
	if r, ok := c.rooms[roomID]; ok {
		if msg := r.find(eventID); msg != nil {
			return id.UserID(msg.Sender)
		}
	}
	return ""
}

func (c *Client) echo(roomID id.RoomID, msg Message) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.rooms[roomID]
	if !ok {
		return // Left meanwhile
	}
	r.Timeline = append(r.Timeline, msg)
	c.changed[roomID.String()] = true
	c.emit()
}

// confirmEcho gives the local echo its event ID, or drops it when sending
// failed or sync already delivered the real event.
func (c *Client) confirmEcho(roomID id.RoomID, txn, eventID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.rooms[roomID]
	if !ok {
		return // Left meanwhile
	}
	echo := r.find(txn)
	if echo == nil {
		return
	}
	if eventID == "" || r.find(eventID) != nil {
		for i := range r.Timeline {
			if r.Timeline[i].ID == txn {
				r.Timeline = append(r.Timeline[:i], r.Timeline[i+1:]...)
				break
			}
		}
	} else {
		echo.ID, echo.Pending = eventID, false
		if r.Sent == nil {
			r.Sent = make(map[string]bool)
		}
		r.Sent[eventID] = true
		r.countReply(*echo)
		c.retryPending(r) // A fast reaction may have arrived first
	}
	c.changed[roomID.String()] = true
	c.emit()
}

// React toggles a reaction: a second press with the same key removes it.
func (c *Client) React(ctx context.Context, roomID, eventID, key string) error {
	rid := id.RoomID(roomID)
	c.mu.Lock()
	var mine string
	if r, ok := c.rooms[rid]; ok {
		if msg := r.find(eventID); msg != nil {
			for _, re := range msg.Reactions {
				for evtID, sender := range re.Events {
					if re.Key == key && sender == c.cli.UserID.String() {
						mine = evtID
					}
				}
			}
		}
	}
	c.mu.Unlock()
	if mine != "" {
		return c.Redact(ctx, roomID, mine, "")
	}
	// Reactions are never encrypted; DontEncrypt keeps mautrix off cli.Crypto,
	// which startCrypto may be setting right now
	_, err := c.cli.SendMessageEvent(ctx, rid, event.EventReaction, &event.ReactionEventContent{
		RelatesTo: event.RelatesTo{EventID: id.EventID(eventID), Type: event.RelAnnotation, Key: key},
	}, mautrix.ReqSendEvent{DontEncrypt: true})
	return err
}

// Redact deletes a message or reaction. Everyone sees the reason, which may
// be empty.
func (c *Client) Redact(ctx context.Context, roomID, eventID, reason string) error {
	_, err := c.cli.RedactEvent(ctx, id.RoomID(roomID), id.EventID(eventID), mautrix.ReqRedact{Reason: reason})
	return err
}

// Report tells the admins of our homeserver about a message.
func (c *Client) Report(ctx context.Context, roomID, eventID, reason string) error {
	return c.cli.ReportEvent(ctx, id.RoomID(roomID), id.EventID(eventID), reason)
}

// MarkRead moves the read receipt and the fully read marker, and takes away
// the unread mark. With read receipts off in the config the receipt is
// private.
func (c *Client) MarkRead(ctx context.Context, roomID, eventID string) error {
	if c.isMarked(roomID) {
		if err := c.SetUnread(ctx, roomID, false); err != nil {
			return err
		}
	}
	req := mautrix.ReqSetReadMarkers{FullyRead: id.EventID(eventID)}
	if config.AppConfig.App.SendReadReceipts {
		req.Read = id.EventID(eventID)
	} else {
		req.ReadPrivate = id.EventID(eventID)
	}
	if err := c.cli.SetReadMarkers(ctx, id.RoomID(roomID), &req); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.rooms[id.RoomID(roomID)]
	if r == nil {
		return nil
	}
	if msg := r.find(eventID); msg != nil {
		r.read(msg.Time.UnixMilli())
	}
	if eventID == r.newest() { // Whatever the clocks of the senders say
		r.Mentions = 0
	}
	c.emit()
	return nil
}

// TypingTimeout is how long the server shows us typing without a refresh.
const TypingTimeout = 6 * time.Second

func (c *Client) Typing(ctx context.Context, roomID string, typing bool) error {
	_, err := c.cli.UserTyping(ctx, id.RoomID(roomID), typing, TypingTimeout)
	return err
}

// Join joins a room by alias or ID, or accepts an invite, and returns its
// ID. via names servers to join a room ID through.
func (c *Client) Join(ctx context.Context, room string, via ...string) (string, error) {
	resp, err := c.cli.JoinRoom(ctx, room, &mautrix.ReqJoinRoom{Via: via})
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	var partner id.UserID
	if r := c.rooms[resp.RoomID]; r != nil && r.InviteDirect && !c.direct[r.ID] {
		partner = r.Inviter
	}
	c.mu.Unlock()
	if partner != "" {
		err = c.addDirect(ctx, partner, resp.RoomID)
	}
	return resp.RoomID.String(), err
}

// addDirect records a direct chat in m.direct.
func (c *Client) addDirect(ctx context.Context, user id.UserID, roomID id.RoomID) error {
	direct := event.DirectChatsEventContent{}
	if err := c.cli.GetAccountData(ctx, event.AccountDataDirectChats.Type, &direct); err != nil && errCode(err) != mautrix.MNotFound.ErrCode {
		return err
	}
	if slices.Contains(direct[user], roomID) {
		return nil
	}
	direct[user] = append(direct[user], roomID)
	return c.cli.SetAccountData(ctx, event.AccountDataDirectChats.Type, &direct)
}

// findDM returns a joined direct chat that the user is still part of, or "".
func (c *Client) findDM(ctx context.Context, user id.UserID) (id.RoomID, error) {
	direct := event.DirectChatsEventContent{}
	if err := c.cli.GetAccountData(ctx, event.AccountDataDirectChats.Type, &direct); err != nil && errCode(err) != mautrix.MNotFound.ErrCode {
		return "", err
	}
	for _, roomID := range direct[user] {
		c.mu.Lock()
		r := c.rooms[roomID]
		joined := r != nil && !r.Left && !r.Invite
		c.mu.Unlock()
		if !joined {
			continue
		}
		var mem event.MemberEventContent
		if err := c.cli.StateEvent(ctx, roomID, event.StateMember, user.String(), &mem); err == nil &&
			(mem.Membership == event.MembershipJoin || mem.Membership == event.MembershipInvite) {
			return roomID, nil
		}
	}
	return "", nil
}

func (c *Client) Leave(ctx context.Context, roomID string) error {
	_, err := c.cli.LeaveRoom(ctx, id.RoomID(roomID))
	return err
}

func (c *Client) Invite(ctx context.Context, roomID, userID string) error {
	_, err := c.cli.InviteUser(ctx, id.RoomID(roomID), &mautrix.ReqInviteUser{UserID: id.UserID(userID)})
	return err
}

// SetNick sets the global display name.
func (c *Client) SetNick(ctx context.Context, name string) error {
	return c.cli.SetDisplayName(ctx, name)
}

func (c *Client) SetTopic(ctx context.Context, roomID, topic string) error {
	_, err := c.cli.SendStateEvent(ctx, id.RoomID(roomID), event.StateTopic, "", &event.TopicEventContent{Topic: topic})
	return err
}

func (c *Client) SetName(ctx context.Context, roomID, name string) error {
	_, err := c.cli.SendStateEvent(ctx, id.RoomID(roomID), event.StateRoomName, "", &event.RoomNameEventContent{Name: name})
	return err
}

// CreateDM returns the direct chat with a user. Without one it creates an
// encrypted room and records it in m.direct.
func (c *Client) CreateDM(ctx context.Context, userID string) (string, error) {
	uid := id.UserID(userID)
	if _, _, err := uid.Parse(); err != nil {
		return "", fmt.Errorf("invalid user ID %q", userID)
	}
	if roomID, err := c.findDM(ctx, uid); err != nil || roomID != "" {
		return roomID.String(), err
	}
	resp, err := c.cli.CreateRoom(ctx, &mautrix.ReqCreateRoom{
		Preset:       "trusted_private_chat",
		IsDirect:     true,
		Invite:       []id.UserID{uid},
		InitialState: []*event.Event{encryptionState()},
	})
	if err != nil {
		return "", err
	}
	return resp.RoomID.String(), c.addDirect(ctx, uid, resp.RoomID)
}

// Members lists the known members of a room, for completion.
func (c *Client) Members(roomID string) []Member {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.rooms[id.RoomID(roomID)]
	if !ok {
		return nil
	}
	members := make([]Member, 0, len(r.Members))
	for uid := range r.Members {
		members = append(members, Member{ID: uid.String(), Name: r.displayName(uid), Avatar: r.Avatars[uid]})
	}
	return members
}

// MyName is the own display name in a room.
func (c *Client) MyName(roomID string) string {
	return c.Name(roomID, c.cli.UserID.String())
}

// Name is the display name of a user in a room.
func (c *Client) Name(roomID, userID string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if r, ok := c.rooms[id.RoomID(roomID)]; ok {
		return r.displayName(id.UserID(userID))
	}
	local, _, _ := id.UserID(userID).Parse()
	return OneLine(local)
}

// EventLink is a matrix.to link to an event.
func EventLink(roomID, eventID string) string {
	return id.RoomID(roomID).EventURI(id.EventID(eventID)).MatrixToURL()
}

// Link is a link to a room, or to a message in it.
type Link struct {
	Room  string // Room ID or alias
	Event string
	Via   []string // Servers to join the room through
}

// ParseLink reads a matrix.to link or a matrix: address. ok is false for
// other links, and for links to users.
func ParseLink(href string) (link Link, ok bool) {
	uri, err := id.ParseMatrixURIOrMatrixToURL(href)
	if err != nil || uri.RoomID() == "" && uri.RoomAlias() == "" {
		return Link{}, false
	}
	link = Link{Room: uri.PrimaryIdentifier(), Event: uri.EventID().String(), Via: uri.Via}
	if _, server, found := strings.Cut(link.Room, ":"); found && len(link.Via) == 0 && uri.RoomID() != "" {
		link.Via = []string{server} // The best guess
	}
	return link, true
}
