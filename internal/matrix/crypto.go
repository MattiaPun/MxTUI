package matrix

import (
	"cmp"
	"context"
	"errors"
	"log"
	"maps"
	"slices"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/crypto/cryptohelper"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// How long a missing room key may take to arrive by itself before we ask
// our other devices and the sender for it.
const keyRequestDelay = 10 * time.Second

var errNoCrypto = errors.New("encryption is not ready yet")

// roomEncrypter is the client's crypto helper. It loads the full member
// list before the first message in a room is encrypted: sync only lazy
// loads members, and a room key shared with half the room is a UTD for
// the other half.
type roomEncrypter struct {
	*cryptohelper.CryptoHelper
	c *Client
}

// It also passes already encrypted content through: the verification helper
// of mautrix v0.34 encrypts in-room events itself, then sends them with
// SendMessageEvent as m.room.message, which would encrypt them twice.
func (e roomEncrypter) Encrypt(ctx context.Context, roomID id.RoomID, evtType event.Type, content any) (*event.EncryptedEventContent, error) {
	if enc, ok := content.(*event.EncryptedEventContent); ok {
		return enc, nil
	}
	// mautrix shares a new room key outside its own lock: messages sent at
	// once while the key rotates would fail.
	// ponytail: one lock for all rooms; one per room if a slow key share
	// in one room is felt in others.
	e.c.encMu.Lock()
	defer e.c.encMu.Unlock()
	if fetched, err := e.c.cli.StateStore.HasFetchedMembers(ctx, roomID); err == nil && !fetched {
		if _, err := e.c.fetchMembers(ctx, e.Machine(), roomID, true); err != nil {
			return nil, err
		}
	}
	return e.CryptoHelper.Encrypt(ctx, roomID, evtType, content)
}

// fetchMembers is cli.Members for every caller. The fetch replaces the member
// list of the state store, so someone who left without sync telling us shows up
// only here: drop the room key then, or they keep reading. Someone new drops it
// too, a shared key is not shared again. locked: the caller holds encMu.
func (c *Client) fetchMembers(ctx context.Context, mach *crypto.OlmMachine, roomID id.RoomID, locked bool, req ...mautrix.ReqMembers) (*mautrix.RespMembers, error) {
	if mach == nil {
		// The key cannot be dropped yet: leave the stored list as it is, so
		// that a later fetch still sees who left.
		cli, err := mautrix.NewClient(c.cli.HomeserverURL.String(), c.cli.UserID, c.cli.AccessToken)
		if err != nil {
			return nil, err
		}
		cli.Client = c.cli.Client
		return cli.Members(ctx, roomID, req...)
	}
	list := func() ([]id.UserID, error) {
		users, err := c.cli.StateStore.GetRoomJoinedOrInvitedMembers(ctx, roomID)
		slices.Sort(users)
		return users, err
	}
	before, err := list()
	if err != nil {
		return nil, err
	}
	resp, err := c.cli.Members(ctx, roomID, req...)
	if err != nil {
		return nil, err
	}
	after, err := list()
	if err != nil || !slices.Equal(before, after) {
		if !locked { // Waits for a message that is being encrypted with the old list
			c.encMu.Lock()
			defer c.encMu.Unlock()
		}
		if err := mach.CryptoStore.RemoveOutboundGroupSession(ctx, roomID); err != nil {
			return nil, err
		}
	}
	return resp, nil
}

// markResent marks a membership event we already handled as no change.
// Servers send state again without prev_content (Tuwunel: our own join after
// each message), which mautrix reads as a new membership and answers by
// dropping the room key. It goes by event ID, not membership: a leave and
// rejoin between two syncs is a new event and must still rotate the key.
// ponytail: memory only, so each member costs at most one rotation per run.
func (c *Client) markResent(_ context.Context, evt *event.Event) {
	if evt.Type.Type != event.StateMember.Type || evt.StateKey == nil || evt.ID == "" {
		return
	}
	key := [2]string{evt.RoomID.String(), *evt.StateKey}
	if c.memberSeen[key] == evt.ID {
		evt.Unsigned.PrevContent = &event.Content{Parsed: evt.Content.Parsed}
		return
	}
	if c.memberSeen == nil {
		c.memberSeen = make(map[[2]string]id.EventID)
	}
	c.memberSeen[key] = evt.ID
}

// decrypt replaces an m.room.encrypted event with its cleartext. On failure
// the event is kept for a retry when its key arrives. Caller holds c.mu.
func (c *Client) decrypt(r *roomData, evt *event.Event) (*event.Event, error) {
	if c.mach == nil {
		r.keepUTD(evt)
		return evt, errNoCrypto
	}
	decrypted, err := c.mach.DecryptMegolmEvent(context.Background(), evt)
	if err != nil {
		r.keepUTD(evt)
		if errors.Is(err, crypto.ErrNoSessionFound) {
			c.requestKeyLater(evt)
		}
		return evt, err
	}
	delete(r.UTD, evt.ID)
	return decrypted, nil
}

// fetchSenderDevices looks up the unknown sender devices of encrypted
// events before they are decrypted under c.mu, where the Olm machine must
// not wait for the server (DisableDecryptKeyFetching). Each device is tried
// once per run. Events without the deprecated sender_key take it from their
// room key, so for those it works once the key is here (see retryUTD).
// Caller must not hold c.mu.
func (c *Client) fetchSenderDevices(ctx context.Context, roomID id.RoomID, evts []*event.Event) {
	type sender struct {
		user    id.UserID
		key     id.SenderKey
		session id.SessionID
	}
	todo := make(map[sender]bool)
	c.mu.Lock()
	mach := c.mach
	for _, evt := range evts {
		parse(evt)
		if content, ok := evt.Content.Parsed.(*event.EncryptedEventContent); ok && mach != nil {
			todo[sender{evt.Sender, content.SenderKey, content.SessionID}] = true
		}
	}
	c.mu.Unlock()
	for s := range todo {
		if s.key == "" {
			sess, err := mach.CryptoStore.GetGroupSession(ctx, roomID, s.session)
			if err != nil || sess == nil {
				continue // No room key yet
			}
			s.key = sess.SenderKey
		}
		key := s.user.String() + "|" + s.key.String()
		c.mu.Lock()
		done := c.devFetched[key]
		if c.devFetched == nil {
			c.devFetched = make(map[string]bool)
		}
		c.devFetched[key] = true
		c.mu.Unlock()
		if done {
			continue
		}
		// Not GetOrFetchDeviceByKey: it hides that the server did not answer
		device, err := mach.CryptoStore.FindDeviceByKey(ctx, s.user, s.key)
		if err == nil && device == nil {
			_, err = mach.FetchKeys(ctx, []id.UserID{s.user}, true)
		}
		if err != nil {
			log.Printf("[CRYPTO] Devices of %s: %v", s.user, err)
			c.mu.Lock()
			delete(c.devFetched, key) // Try again with the next message
			c.mu.Unlock()
		}
	}
}

func (r *roomData) keepUTD(evt *event.Event) {
	if r.UTD == nil {
		r.UTD = make(map[id.EventID]*event.Event)
	}
	r.UTD[evt.ID] = evt
}

// requestKeyLater asks for a missing room key if it does not arrive on its
// own. Each session is asked for once per run. Caller holds c.mu.
func (c *Client) requestKeyLater(evt *event.Event) {
	content, ok := evt.Content.Parsed.(*event.EncryptedEventContent)
	if !ok || c.keyRequested[content.SessionID] || c.crypto == nil {
		return
	}
	if c.keyRequested == nil {
		c.keyRequested = make(map[id.SessionID]bool)
	}
	c.keyRequested[content.SessionID] = true
	helper, mach := c.crypto, c.mach
	roomID, user := evt.RoomID, evt.Sender // retryUTD writes to the event
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if !mach.WaitForSession(ctx, roomID, content.SenderKey, content.SessionID, keyRequestDelay) {
			helper.RequestSession(ctx, roomID, content.SenderKey, content.SessionID, user, "") // Any device: device_id is deprecated in events
		}
	}()
}

// onSessionReceived retries the messages a new room key unlocks. It runs on
// its own goroutine: the Olm machine may call it with its locks held.
func (c *Client) onSessionReceived(_ context.Context, roomID id.RoomID, sessionID id.SessionID, _ uint32) {
	go c.retryUTD(roomID, sessionID)
	c.backupSoon()
}

func (c *Client) retryUTD(roomID id.RoomID, sessionID id.SessionID) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c.fetchSenderDevices(ctx, roomID, c.utdOf(roomID, sessionID))
	// A verification step can arrive before the room key it was encrypted
	// with, so it is only readable here; hand it on like a synced one.
	if verify := c.retryUTDLocked(roomID, sessionID); len(verify) > 0 {
		// r.UTD is a map: restore the order the steps were sent in
		slices.SortFunc(verify, func(a, b *event.Event) int { return cmp.Compare(a.Timestamp, b.Timestamp) })
		c.dispatchVerification(ctx, verify)
	}
}

// utdOf returns the undecryptable events of one room key.
func (c *Client) utdOf(roomID id.RoomID, sessionID id.SessionID) []*event.Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	var evts []*event.Event
	if r, ok := c.rooms[roomID]; ok {
		for _, evt := range r.UTD {
			parse(evt)
			if content, ok := evt.Content.Parsed.(*event.EncryptedEventContent); ok && content.SessionID == sessionID {
				evts = append(evts, evt)
			}
		}
	}
	return evts
}

func (c *Client) retryUTDLocked(roomID id.RoomID, sessionID id.SessionID) (verify []*event.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.rooms[roomID]
	if !ok {
		return nil
	}
	// In the order sent: the end of a poll before a later edit
	utd := slices.SortedFunc(maps.Values(r.UTD), func(a, b *event.Event) int { return cmp.Compare(a.Timestamp, b.Timestamp) })
	for _, evt := range utd {
		eventID := evt.ID
		parse(evt)
		evt.RoomID = roomID
		content, ok := evt.Content.Parsed.(*event.EncryptedEventContent)
		if !ok || content.SessionID != sessionID {
			continue
		}
		decrypted, err := c.decrypt(r, evt)
		if err != nil {
			continue
		}
		c.changed[roomID.String()] = true
		if isVerification(decrypted) {
			verify = append(verify, decrypted)
		}
		if isRelation(decrypted) {
			r.remove(eventID.String())
			delete(r.late, eventID)
			c.applyRelations(r, []*event.Event{decrypted}) // Waits if its target is not loaded
			continue
		}
		msg, ok := c.convert(r, decrypted)
		if old := r.find(eventID.String()); old != nil && ok {
			// Keep what other events already attached to the placeholder.
			msg.Reactions, msg.SeenBy = old.Reactions, old.SeenBy
			if old.ThreadCount > msg.ThreadCount {
				msg.ThreadCount, msg.ThreadLast, msg.ThreadLatest = old.ThreadCount, old.ThreadLast, old.ThreadLatest
			}
			*old = msg
		} else if !ok {
			r.remove(eventID.String())
		}
		if _, late := r.late[eventID]; late && ok {
			c.judge(r, decrypted, msg)
		}
		delete(r.late, eventID)
	}
	c.retryPending(r) // Edits that waited for their target to decrypt
	c.emit()
	return verify
}

// remove drops a message that turned out to be none.
func (r *roomData) remove(eventID string) {
	is := func(m Message) bool { return m.ID == eventID }
	r.Timeline = slices.DeleteFunc(r.Timeline, is)
	for root := range r.threads {
		r.threads[root] = slices.DeleteFunc(r.threads[root], is)
	}
}

// utdBody explains why a message could not be decrypted.
func utdBody(err error) string {
	switch {
	case errors.Is(err, errNoCrypto):
		return "Unable to decrypt: encryption is not available"
	case errors.Is(err, crypto.ErrNoSessionFound):
		return "Unable to decrypt: waiting for the key from the sender"
	case errors.Is(err, crypto.ErrDuplicateMessageIndex):
		return "Unable to decrypt: possible replay attack"
	}
	return "Unable to decrypt: " + err.Error()
}

// shieldFor maps the trust of a decrypted event's sender device to a shield.
func shieldFor(trust id.TrustState) Shield {
	switch {
	case trust >= id.TrustStateCrossSignedVerified:
		return ShieldVerified
	case trust == id.TrustStateCrossSignedTOFU, trust == id.TrustStateBackup:
		return ShieldNone // Encrypted by a device its owner signed: Element shows no warning either
	}
	return ShieldUnverified
}

// refreshShields re-resolves the sender trust of decrypted messages, after a
// verification or a device list change made it stale.
func (c *Client) refreshShields(ctx context.Context) {
	type sender struct {
		user   id.UserID
		device id.DeviceID
	}
	c.mu.Lock()
	mach := c.mach
	seen := make(map[sender]Shield)
	for _, r := range c.rooms {
		for m := range r.messages() {
			if m.DeviceID != "" {
				seen[sender{id.UserID(m.Sender), id.DeviceID(m.DeviceID)}] = ShieldNone
			}
		}
	}
	c.mu.Unlock()
	if mach == nil || len(seen) == 0 {
		return
	}

	for s := range seen {
		device, err := mach.CryptoStore.GetDevice(ctx, s.user, s.device)
		if err == nil && device == nil {
			seen[s] = ShieldUnverified
			continue
		}
		var trust id.TrustState
		if err == nil {
			trust, err = mach.ResolveTrustContext(ctx, device)
		}
		if err != nil {
			log.Printf("[CRYPTO] Resolve trust of %s %s: %v", s.user, s.device, err)
			delete(seen, s) // Unknown: keep the shield
			continue
		}
		seen[s] = shieldFor(trust)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	for roomID, r := range c.rooms {
		for m := range r.messages() {
			if m.DeviceID == "" {
				continue
			}
			// Not in seen: it arrived meanwhile, with a shield of its own
			if shield, ok := seen[sender{id.UserID(m.Sender), id.DeviceID(m.DeviceID)}]; ok && shield != m.Shield {
				m.Shield = shield
				c.changed[roomID.String()] = true
			}
		}
	}
	c.emit()
}

// retryAllUTD tries the saved undecryptable messages once at startup: their
// keys may have arrived after the last save.
func (c *Client) retryAllUTD() {
	type key struct {
		room id.RoomID
		sess id.SessionID
	}
	todo := map[key]bool{}
	c.mu.Lock()
	for roomID, r := range c.rooms {
		for _, evt := range r.UTD {
			parse(evt)
			if content, ok := evt.Content.Parsed.(*event.EncryptedEventContent); ok {
				todo[key{roomID, content.SessionID}] = true
			}
		}
	}
	c.mu.Unlock()
	for k := range todo {
		c.retryUTD(k.room, k.sess)
	}
}

// RoomTrust is the encryption state shown in the room header.
type RoomTrust int

const (
	TrustPlain      RoomTrust = iota // Not encrypted
	TrustEncrypted                   // Encrypted, not everyone verified
	TrustVerified                    // Every session of every member is verified
	TrustUnverified                  // A verified user has a session they did not verify
)

// RoomTrust checks the sessions of every member of an encrypted room.
func (c *Client) RoomTrust(ctx context.Context, roomID string) (RoomTrust, error) {
	c.mu.Lock()
	r, ok := c.rooms[id.RoomID(roomID)]
	encrypted := ok && r.Encrypted
	mach := c.mach
	c.mu.Unlock()
	if !encrypted {
		return TrustPlain, nil
	}
	if mach == nil {
		return TrustEncrypted, nil
	}
	if fetched, err := c.cli.StateStore.HasFetchedMembers(ctx, id.RoomID(roomID)); err == nil && !fetched {
		if _, err := c.fetchMembers(ctx, mach, id.RoomID(roomID), false); err != nil {
			return TrustEncrypted, err
		}
	}
	members, err := c.cli.StateStore.GetRoomJoinedOrInvitedMembers(ctx, id.RoomID(roomID))
	if err != nil {
		return TrustEncrypted, err
	}
	var missing []id.UserID
	for _, user := range members {
		if devices, err := mach.CryptoStore.GetDevices(ctx, user); err == nil && len(devices) == 0 {
			missing = append(missing, user)
		}
	}
	if len(missing) > 0 {
		if _, err := mach.FetchKeys(ctx, missing, true); err != nil {
			return TrustEncrypted, err
		}
	}

	result := TrustVerified
	for _, user := range members {
		userTrusted, _ := mach.IsUserTrusted(ctx, user)
		devices, err := mach.CryptoStore.GetDevices(ctx, user)
		if err != nil {
			return TrustEncrypted, err
		}
		for _, dev := range devices {
			trust, _ := mach.ResolveTrustContext(ctx, dev)
			if trust >= id.TrustStateCrossSignedVerified {
				continue
			}
			if userTrusted {
				return TrustUnverified, nil
			}
			result = TrustEncrypted
		}
		if !userTrusted {
			result = TrustEncrypted
		}
	}
	return result, nil
}

// DMPartner returns the other member of a direct chat or a two-person room,
// or "" for other rooms.
func (c *Client) DMPartner(roomID string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if r, ok := c.rooms[id.RoomID(roomID)]; ok {
		return c.partner(r)
	}
	return ""
}

// partner is DMPartner for callers that hold c.mu.
func (c *Client) partner(r *roomData) string {
	if !c.isDirect(r) && r.MemberSize != 2 {
		return ""
	}
	for _, h := range r.Heroes {
		if h != c.cli.UserID {
			return h.String()
		}
	}
	for uid := range r.Members {
		if uid != c.cli.UserID {
			return uid.String()
		}
	}
	return ""
}
