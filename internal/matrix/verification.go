package matrix

import (
	"context"
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/crypto/verificationhelper"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// VerifyStep is where a verification stands. The UI shows one popup per step.
type VerifyStep int

const (
	VerifyRequested VerifyStep = iota // They asked us: accept or decline
	VerifyWaiting                     // We asked them: waiting for them to accept
	VerifyReady                       // Both accepted: start SAS, or let them scan our QR
	VerifySAS                         // Compare the emoji or numbers
	VerifyScanned                     // They scanned our QR: confirm they show success
	VerifyDone
	VerifyCancelled
)

type SASEmoji struct {
	Emoji string
	Name  string
}

// VerifyMsg reports a verification step to the UI.
type VerifyMsg struct {
	TxnID    string
	Step     VerifyStep
	UserID   string
	DeviceID string
	SAS      bool   // Ready: both sides support SAS
	QR       []byte // Ready: our QR code payload, when they can scan it
	Emojis   []SASEmoji
	Decimals []int
	Reason   string // Cancelled: why
}

// Self reports whether we verify another device of our own account.
func (v VerifyMsg) Self(me string) bool { return v.UserID == me }

// How old an in-room verification event may be to still matter. Older ones
// are history: dispatching them would answer long-dead requests.
const verifyMaxAge = 10 * time.Minute

// verifier receives the verification helper callbacks. They may run with
// the helper's lock held, so they only forward to the UI.
type verifier struct{ c *Client }

func (v verifier) VerificationRequested(ctx context.Context, txnID id.VerificationTransactionID, from id.UserID, fromDevice id.DeviceID) {
	v.c.refreshKeys(ctx, from)
	v.c.send(VerifyMsg{TxnID: txnID.String(), Step: VerifyRequested, UserID: from.String(), DeviceID: fromDevice.String()})
}

func (v verifier) VerificationReady(_ context.Context, txnID id.VerificationTransactionID, otherDevice id.DeviceID, sas, _ bool, qr *verificationhelper.QRCode) {
	msg := VerifyMsg{TxnID: txnID.String(), Step: VerifyReady, DeviceID: otherDevice.String(), SAS: sas}
	if qr != nil {
		msg.QR = qr.Bytes()
	}
	v.c.send(msg)
}

func (v verifier) VerificationCancelled(_ context.Context, txnID id.VerificationTransactionID, code event.VerificationCancelCode, reason string) {
	v.c.send(VerifyMsg{TxnID: txnID.String(), Step: VerifyCancelled, Reason: cancelReason(code, reason)})
	v.c.setVerifyRoom("")
}

func (v verifier) VerificationDone(_ context.Context, txnID id.VerificationTransactionID, _ event.VerificationMethod) {
	v.c.send(VerifyMsg{TxnID: txnID.String(), Step: VerifyDone})
	v.c.setVerifyRoom("")
	go v.c.afterVerification()
}

func (v verifier) ShowSAS(_ context.Context, txnID id.VerificationTransactionID, emojis []rune, names []string, decimals []int) {
	msg := VerifyMsg{TxnID: txnID.String(), Step: VerifySAS, Decimals: decimals}
	for i, e := range emojis {
		msg.Emojis = append(msg.Emojis, SASEmoji{Emoji: string(e), Name: names[i]})
	}
	v.c.send(msg)
}

func (v verifier) QRCodeScanned(_ context.Context, txnID id.VerificationTransactionID) {
	v.c.send(VerifyMsg{TxnID: txnID.String(), Step: VerifyScanned})
}

func cancelReason(code event.VerificationCancelCode, reason string) string {
	switch code {
	case event.VerificationCancelCodeTimeout:
		return "The verification timed out."
	case event.VerificationCancelCodeSASMismatch, event.VerificationCancelCodeKeyMismatch:
		return "The emoji did not match. Nobody was verified; you may be under attack."
	case event.VerificationCancelCodeAccepted:
		return "Another device answered the request."
	}
	if reason == "" {
		return "The verification was cancelled (" + string(code) + ")."
	}
	return "The verification was cancelled: " + reason
}

// initVerification starts the verification helper on a private syncer: the
// client feeds it to-device and in-room verification events itself, under
// both sync APIs (see dispatchVerification). We show our QR code but never
// scan, a terminal has no camera.
func (c *Client) initVerification(ctx context.Context) error {
	vsyncer := mautrix.NewDefaultSyncer()
	main := c.cli.Syncer
	c.cli.Syncer = vsyncer // Init registers its handlers on the client's syncer
	vstore := &lockedStore{s: verificationhelper.NewInMemoryVerificationStore()}
	verify := verificationhelper.NewVerificationHelper(c.cli, c.mach, vstore, verifier{c}, true, false, true)
	err := verify.Init(ctx)
	c.cli.Syncer = main
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.vsyncer, c.vstore, c.verify = vsyncer, vstore, verify
	c.mu.Unlock()
	return nil
}

// cryptoRefs are the E2EE parts startCrypto sets on the sync goroutine.
type cryptoRefs struct {
	mach    *crypto.OlmMachine
	verify  *verificationhelper.VerificationHelper
	vsyncer *mautrix.DefaultSyncer
	vstore  *lockedStore
}

// refs copies them under c.mu, for user actions that run beside sync.
// Each is set once: helpers called after a non-nil check through refs may
// read the fields directly.
func (c *Client) refs() cryptoRefs {
	c.mu.Lock()
	defer c.mu.Unlock()
	return cryptoRefs{mach: c.mach, verify: c.verify, vsyncer: c.vsyncer, vstore: c.vstore}
}

// isVerification reports to-device and in-room verification events, and the
// in-room request, which is an m.room.message.
func isVerification(evt *event.Event) bool {
	if strings.HasPrefix(evt.Type.Type, "m.key.verification.") {
		return true
	}
	if evt.Type != event.EventMessage {
		return false
	}
	content, ok := evt.Content.Parsed.(*event.MessageEventContent)
	return ok && content.MsgType == event.MsgVerificationRequest
}

// dispatchVerification hands verification events to the helper. Runs on
// the sync goroutine, outside c.mu: the helper answers over the network.
func (c *Client) dispatchVerification(ctx context.Context, evts []*event.Event) {
	vsyncer := c.refs().vsyncer // retryUTD calls in from its own goroutine
	if vsyncer == nil {
		return
	}
	c.vmu.Lock()
	defer c.vmu.Unlock()
	for _, evt := range evts {
		if evt.Type.Class != event.ToDeviceEventType {
			if time.Since(time.UnixMilli(evt.Timestamp)) > verifyMaxAge {
				continue
			}
			evt.Type.Class = event.MessageEventType
			if content, ok := evt.Content.Parsed.(*event.MessageEventContent); ok && content.MsgType == event.MsgVerificationRequest && content.To == c.cli.UserID {
				c.setVerifyRoom(evt.RoomID) // They asked us in a room: follow it like our own request
			}
			// mautrix v0.34 keys in-room transactions by evt.ID, but only the
			// request's ID is the transaction ID; later steps point at it.
			if rel, ok := evt.Content.Parsed.(event.Relatable); ok && evt.Type != event.EventMessage {
				if to := rel.OptionalGetRelatesTo(); to != nil && to.EventID != "" {
					copied := *evt
					copied.ID = to.EventID
					evt = &copied
				}
			}
		}
		if c.holdVerification(evt) {
			continue
		}
		vsyncer.Dispatch(c.cli.Log.WithContext(ctx), evt)
	}
}

// holdVerification keeps their SAS MAC, and what follows it, until we
// confirmed the emoji. mautrix v0.34 checks their master key against our
// own when we confirm last, which fails every verification of another
// user; handled after our confirmation, the MAC takes the working path.
// Caller holds c.vmu.
func (c *Client) holdVerification(evt *event.Event) bool {
	txn := id.VerificationTransactionID(evt.ID)
	if t, ok := evt.Content.Parsed.(event.VerificationTransactionable); ok && txn == "" {
		txn = t.GetTransactionID()
	}
	if evt.Type == event.ToDeviceVerificationCancel || evt.Type == event.InRoomVerificationCancel {
		delete(c.heldVerify, txn) // Nothing left to confirm
		return false
	}
	isMAC := evt.Type == event.ToDeviceVerificationMAC || evt.Type == event.InRoomVerificationMAC
	if len(c.heldVerify[txn]) == 0 && (!isMAC || c.confirmedSAS[txn]) {
		return false
	}
	if c.heldVerify == nil {
		c.heldVerify = make(map[id.VerificationTransactionID][]*event.Event)
	}
	c.heldVerify[txn] = append(c.heldVerify[txn], evt)
	return true
}

// StartVerification asks another of our devices to verify this one (empty
// userID), or another user. With a DM room the request goes in the room,
// as other clients expect for users; otherwise to-device.
func (c *Client) StartVerification(ctx context.Context, userID, roomID string) (string, error) {
	v := c.refs()
	if v.verify == nil {
		return "", errNoCrypto
	}
	if userID == "" {
		userID = c.cli.UserID.String()
	}
	c.refreshKeys(ctx, id.UserID(userID))
	if userID == c.cli.UserID.String() {
		txn, err := v.verify.StartVerification(ctx, c.cli.UserID)
		return txn.String(), err
	}
	if roomID == "" {
		txn, err := v.verify.StartVerification(ctx, id.UserID(userID))
		return txn.String(), err
	}
	c.setVerifyRoom(id.RoomID(roomID))
	txn, err := v.verify.StartInRoomVerification(ctx, id.RoomID(roomID), id.UserID(userID))
	if err != nil {
		c.setVerifyRoom("")
	}
	return txn.String(), err
}

// What NewVerificationHelper(..., true, false, true) offers: SAS, and
// showing our QR code.
var verifyMethods = []event.VerificationMethod{event.VerificationMethodSAS, event.VerificationMethodQRCodeShow, event.VerificationMethodReciprocate}

// VerifyDevice asks one of our other devices to verify this one. mautrix's
// StartVerification asks all of them, so the request goes out here and the
// helper learns of it through its store, saved as StartVerification would.
func (c *Client) VerifyDevice(ctx context.Context, deviceID string) (string, error) {
	v := c.refs()
	if v.verify == nil {
		return "", errNoCrypto
	}
	device := id.DeviceID(deviceID)
	if device == c.cli.DeviceID {
		return "", errors.New("this is the current session")
	}
	c.refreshKeys(ctx, c.cli.UserID)
	txnID := id.NewVerificationTransactionID()
	now := time.Now()
	// Saved first: their answer may come back before the send returns
	err := v.vstore.SaveVerificationTransaction(ctx, verificationhelper.VerificationTransaction{
		ExpirationTime:    jsontime.UM(now.Add(verifyMaxAge)),
		VerificationState: verificationhelper.VerificationStateRequested,
		TransactionID:     txnID,
		TheirUserID:       c.cli.UserID,
		SentToDeviceIDs:   []id.DeviceID{device},
	})
	if err != nil {
		return "", err
	}
	content := &event.Content{Parsed: &event.VerificationRequestEventContent{
		ToDeviceVerificationEvent: event.ToDeviceVerificationEvent{TransactionID: txnID},
		FromDevice:                c.cli.DeviceID,
		Methods:                   verifyMethods,
		Timestamp:                 jsontime.UM(now),
	}}
	_, err = c.cli.SendToDevice(ctx, event.ToDeviceVerificationRequest, &mautrix.ReqSendToDevice{
		Messages: map[id.UserID]map[id.DeviceID]*event.Content{c.cli.UserID: {device: content}},
	})
	if err != nil {
		_ = v.vstore.DeleteVerification(ctx, txnID)
		return "", err
	}
	time.AfterFunc(verifyMaxAge, func() {
		// Fails once the verification ended: then there is nothing to time out
		if v.verify.CancelVerification(context.Background(), txnID, event.VerificationCancelCodeTimeout, "verification timed out") == nil {
			c.send(VerifyMsg{TxnID: txnID.String(), Step: VerifyCancelled, Reason: cancelReason(event.VerificationCancelCodeTimeout, "")})
		}
	})
	return txnID.String(), nil
}

// lockedStore guards the helper's transactions: the helper serializes its
// own calls, VerifyDevice adds one from outside.
type lockedStore struct {
	mu sync.Mutex
	s  *verificationhelper.InMemoryVerificationStore
}

func (l *lockedStore) DeleteVerification(ctx context.Context, txnID id.VerificationTransactionID) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.s.DeleteVerification(ctx, txnID)
}

func (l *lockedStore) GetVerificationTransaction(ctx context.Context, txnID id.VerificationTransactionID) (verificationhelper.VerificationTransaction, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.s.GetVerificationTransaction(ctx, txnID)
}

func (l *lockedStore) SaveVerificationTransaction(ctx context.Context, txn verificationhelper.VerificationTransaction) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.s.SaveVerificationTransaction(ctx, txn)
}

func (l *lockedStore) FindVerificationTransactionForUserDevice(ctx context.Context, userID id.UserID, deviceID id.DeviceID) (verificationhelper.VerificationTransaction, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.s.FindVerificationTransactionForUserDevice(ctx, userID, deviceID)
}

func (l *lockedStore) GetAllVerificationTransactions(ctx context.Context) ([]verificationhelper.VerificationTransaction, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.s.GetAllVerificationTransactions(ctx)
}

func (c *Client) AcceptVerification(ctx context.Context, txnID string) error {
	v := c.refs()
	if v.verify == nil {
		return errNoCrypto
	}
	return v.verify.AcceptVerification(ctx, id.VerificationTransactionID(txnID))
}

func (c *Client) StartSAS(ctx context.Context, txnID string) error {
	v := c.refs()
	if v.verify == nil {
		return errNoCrypto
	}
	return v.verify.StartSAS(ctx, id.VerificationTransactionID(txnID))
}

func (c *Client) ConfirmSAS(ctx context.Context, txnID string) error {
	v := c.refs()
	if v.verify == nil {
		return errNoCrypto
	}
	txn := id.VerificationTransactionID(txnID)
	if err := v.verify.ConfirmSAS(ctx, txn); err != nil {
		return err
	}
	c.vmu.Lock()
	defer c.vmu.Unlock()
	if c.confirmedSAS == nil {
		c.confirmedSAS = make(map[id.VerificationTransactionID]bool)
	}
	c.confirmedSAS[txn] = true
	held := c.heldVerify[txn]
	delete(c.heldVerify, txn)
	for _, evt := range held {
		v.vsyncer.Dispatch(c.cli.Log.WithContext(ctx), evt)
	}
	return nil
}

func (c *Client) ConfirmQRScanned(ctx context.Context, txnID string) error {
	v := c.refs()
	if v.verify == nil {
		return errNoCrypto
	}
	return v.verify.ConfirmQRCodeScanned(ctx, id.VerificationTransactionID(txnID))
}

// CancelVerification ends a verification. mismatch reports emoji that did
// not match, so the other side warns too.
func (c *Client) CancelVerification(ctx context.Context, txnID string, mismatch bool) error {
	v := c.refs()
	if v.verify == nil {
		return errNoCrypto
	}
	code, reason := event.VerificationCancelCodeUser, "The user cancelled the verification."
	if mismatch {
		code, reason = event.VerificationCancelCodeSASMismatch, "The emoji did not match."
	}
	return v.verify.CancelVerification(ctx, id.VerificationTransactionID(txnID), code, reason)
}

// refreshKeys fetches the devices and cross-signing keys of the other side
// of a verification: the MAC check compares against them, and a cached
// copy may predate their cross-signing setup.
func (c *Client) refreshKeys(ctx context.Context, user id.UserID) {
	mach := c.refs().mach
	if mach == nil {
		return
	}
	if _, err := mach.FetchKeys(ctx, []id.UserID{user}, true); err != nil {
		log.Printf("[CRYPTO] Fetch keys of %s: %v", user, err)
	}
}

// setVerifyRoom subscribes sliding sync to the room of an in-room
// verification, so no step drops out of the 1-event room list timeline.
func (c *Client) setVerifyRoom(roomID id.RoomID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.slide.verifyRoom == roomID {
		return
	}
	c.slide.verifyRoom = roomID
	c.slide.wake()
}

// afterVerification refreshes trust once a verification finished. A newly
// verified own device asks our other devices for the cross-signing and
// backup keys, which they only share with verified devices.
func (c *Client) afterVerification() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c.refreshKeys(ctx, c.cli.UserID)
	if c.mach.CrossSigningKeys == nil {
		c.requestSecrets(ctx)
	}
	c.refreshShields(ctx)
	c.sendStatus(ctx)
}
