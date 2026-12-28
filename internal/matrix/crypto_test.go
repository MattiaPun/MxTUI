package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/crypto/backup"
	"maunium.net/go/mautrix/crypto/olm"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// withMachine gives the test client an in-memory Olm machine.
func withMachine(t *testing.T, c *Client) {
	t.Helper()
	c.cli.DeviceID = "DEV"
	mach := crypto.NewOlmMachine(c.cli, nil, crypto.NewMemoryStore(nil), mautrix.NewMemoryStateStore().(crypto.StateStore))
	if err := mach.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	mach.DisableDecryptKeyFetching = true // No server in tests
	mach.SessionReceived = c.onSessionReceived
	c.mach = mach
}

// megolm encrypts one message as a sender outside the test client would.
func megolm(t *testing.T, sess olm.OutboundGroupSession, eventID, body string) *event.Event {
	t.Helper()
	return megolmContent(t, sess, eventID, `{"msgtype":"m.text","body":"`+body+`"}`)
}

func megolmContent(t *testing.T, sess olm.OutboundGroupSession, eventID, content string) *event.Event {
	t.Helper()
	plain := `{"type":"m.room.message","room_id":"` + roomID.String() + `","content":` + content + `}`
	ciphertext, err := sess.Encrypt([]byte(plain))
	if err != nil {
		t.Fatal(err)
	}
	return &event.Event{
		ID:        id.EventID(eventID),
		Type:      event.EventEncrypted,
		Sender:    "@bob:example.org",
		Timestamp: 1000,
		Content: event.Content{Parsed: &event.EncryptedEventContent{
			Algorithm:        id.AlgorithmMegolmV1,
			SenderKey:        "sender",
			SessionID:        sess.ID(),
			MegolmCiphertext: ciphertext,
		}},
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatal("condition not met in time")
}

func TestUTDResolvesWhenKeyArrives(t *testing.T) {
	c := testClient(t)
	withMachine(t, c)
	sess, err := olm.NewOutboundGroupSession()
	if err != nil {
		t.Fatal(err)
	}
	sessionKey := sess.Key() // Index 0, before any message

	c.mu.Lock()
	c.applyRoom(roomID, roomUpdate{Timeline: []*event.Event{megolm(t, sess, "$1", "secret")}})
	c.mu.Unlock()

	got := c.Timeline(roomID.String())
	if len(got) != 1 || got[0].Kind != KindEncrypted || !strings.HasPrefix(got[0].Body, "Unable to decrypt") {
		t.Fatalf("want a UTD placeholder, got %+v", got)
	}

	igs, err := crypto.NewInboundGroupSession("sender", "signing", roomID, sessionKey, 0, 0, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.mach.StoreGroupSession(context.Background(), igs); err != nil {
		t.Fatal(err)
	}

	waitFor(t, func() bool {
		got := c.Timeline(roomID.String())
		return len(got) == 1 && got[0].Kind == KindText && got[0].Body == "secret"
	})
	got = c.Timeline(roomID.String())
	if got[0].Shield != ShieldUnverified {
		t.Errorf("unknown sender device: shield %v, want unverified", got[0].Shield)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.rooms[roomID].UTD) != 0 {
		t.Errorf("UTD not cleared: %v", c.rooms[roomID].UTD)
	}
}

func TestDecryptWithKnownKey(t *testing.T) {
	c := testClient(t)
	withMachine(t, c)
	sess, _ := olm.NewOutboundGroupSession()
	igs, err := crypto.NewInboundGroupSession("sender", "signing", roomID, sess.Key(), 0, 0, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.mach.StoreGroupSession(context.Background(), igs); err != nil {
		t.Fatal(err)
	}

	c.mu.Lock()
	c.applyRoom(roomID, roomUpdate{
		state:    events(t, `{"type":"m.room.encryption","state_key":"","content":{"algorithm":"m.megolm.v1.aes-sha2"}}`),
		Timeline: append([]*event.Event{megolm(t, sess, "$1", "hi")}, events(t, `{"type":"m.room.message","event_id":"$2","sender":"@bob:example.org","origin_server_ts":2000,"content":{"msgtype":"m.text","body":"plain"}}`)...),
	})
	c.mu.Unlock()

	got := c.Timeline(roomID.String())
	if len(got) != 2 || got[0].Body != "hi" || got[1].Body != "plain" {
		t.Fatalf("timeline: %+v", got)
	}
	if got[1].Shield != ShieldUnencrypted {
		t.Errorf("plaintext in an encrypted room: shield %v, want unencrypted", got[1].Shield)
	}
}

func TestShieldFor(t *testing.T) {
	for trust, want := range map[id.TrustState]Shield{
		id.TrustStateVerified:             ShieldVerified,
		id.TrustStateCrossSignedVerified:  ShieldVerified,
		id.TrustStateCrossSignedTOFU:      ShieldNone,
		id.TrustStateBackup:               ShieldNone,
		id.TrustStateCrossSignedUntrusted: ShieldUnverified,
		id.TrustStateUnknownDevice:        ShieldUnverified,
		id.TrustStateUnset:                ShieldUnverified,
	} {
		if got := shieldFor(trust); got != want {
			t.Errorf("shieldFor(%s) = %v, want %v", trust, got, want)
		}
	}
}

func TestHoldMACUntilConfirmed(t *testing.T) {
	c := testClient(t)
	mac := &event.Event{Type: event.ToDeviceVerificationMAC, Content: event.Content{Parsed: &event.VerificationMACEventContent{
		ToDeviceVerificationEvent: event.ToDeviceVerificationEvent{TransactionID: "txn"},
	}}}
	done := &event.Event{Type: event.ToDeviceVerificationDone, Content: event.Content{Parsed: &event.VerificationDoneEventContent{
		ToDeviceVerificationEvent: event.ToDeviceVerificationEvent{TransactionID: "txn"},
	}}}
	other := &event.Event{Type: event.ToDeviceVerificationKey, Content: event.Content{Parsed: &event.VerificationKeyEventContent{
		ToDeviceVerificationEvent: event.ToDeviceVerificationEvent{TransactionID: "other"},
	}}}

	if !c.holdVerification(mac) {
		t.Fatal("MAC before our confirmation must wait")
	}
	if !c.holdVerification(done) {
		t.Fatal("done after a held MAC must wait behind it")
	}
	if c.holdVerification(other) {
		t.Fatal("other transactions pass")
	}
	if held := c.heldVerify["txn"]; len(held) != 2 || held[0] != mac || held[1] != done {
		t.Fatalf("held out of order: %v", held)
	}

	c.heldVerify = nil
	c.confirmedSAS = map[id.VerificationTransactionID]bool{"txn": true}
	if c.holdVerification(mac) {
		t.Error("MAC after our confirmation passes")
	}
}

func TestInRoomVerificationRequestIsVerification(t *testing.T) {
	evts := events(t,
		`{"type":"m.room.message","content":{"msgtype":"m.key.verification.request","to":"@me:example.org","from_device":"X","methods":["m.sas.v1"]}}`,
		`{"type":"m.room.message","content":{"msgtype":"m.text","body":"hi"}}`,
		`{"type":"m.key.verification.ready","content":{"from_device":"X","methods":["m.sas.v1"],"m.relates_to":{"rel_type":"m.reference","event_id":"$req"}}}`,
	)
	for _, evt := range evts {
		parse(evt)
	}
	if !isVerification(evts[0]) || isVerification(evts[1]) || !isVerification(evts[2]) {
		t.Error("wrong verification event detection")
	}
}

// Secrets from other devices are checked against the published keys
func TestSeedPublicKey(t *testing.T) {
	mach := crypto.NewOlmMachine(&mautrix.Client{UserID: "@me:example.org"}, nil, crypto.NewMemoryStore(nil), mautrix.NewMemoryStateStore().(crypto.StateStore))
	keys, err := mach.GenerateCrossSigningKeys()
	if err != nil {
		t.Fatal(err)
	}
	if got := seedPublicKey(keys.Seeds().SelfSigningKey); got != keys.PublicKeys().SelfSigningKey {
		t.Errorf("seed gives %s, want %s", got, keys.PublicKeys().SelfSigningKey)
	}
}

func TestFailedResetKeepsSecretStorage(t *testing.T) {
	var writes []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			writes = append(writes, r.URL.Path)
		}
		w.WriteHeader(http.StatusUnauthorized) // Wrong password, every time
		_, _ = w.Write([]byte(`{"errcode":"M_FORBIDDEN","session":"s","flows":[{"stages":["m.login.password"]}]}`))
	}))
	defer srv.Close()
	c := testClient(t)
	c.cli.HomeserverURL, _ = url.Parse(srv.URL)
	withMachine(t, c)

	if err := c.ResetRecovery(context.Background(), "wrong"); err == nil {
		t.Fatal("reset with a wrong password succeeded")
	}
	if len(writes) > 0 {
		t.Errorf("account data written before the password was accepted: %v", writes)
	}
	if c.mach.CrossSigningKeys != nil {
		t.Error("unpublished cross-signing keys kept")
	}
}

// lateKey stores the room key of sess, as if it arrived after its messages,
// and retries the messages it unlocks.
func lateKey(t *testing.T, c *Client, sess olm.OutboundGroupSession, key string) {
	t.Helper()
	igs, err := crypto.NewInboundGroupSession("sender", "signing", roomID, key, 0, 0, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	c.mach.SessionReceived = nil
	if err := c.mach.StoreGroupSession(context.Background(), igs); err != nil {
		t.Fatal(err)
	}
	c.retryUTD(roomID, sess.ID())
}

func TestLateKeyAndRelations(t *testing.T) {
	c := testClient(t)
	withMachine(t, c)
	sess, _ := olm.NewOutboundGroupSession()
	key := sess.Key()
	const edit = `{"msgtype":"m.text","body":"* fixed","m.new_content":{"msgtype":"m.text","body":"fixed"},"m.relates_to":{"rel_type":"m.replace","event_id":"$3"}}`
	c.applyRoom(roomID, roomUpdate{Timeline: []*event.Event{
		megolm(t, sess, "$1", "deleted later"),
		megolm(t, sess, "$2", "typo"),
		megolmContent(t, sess, "$e", edit), // Edits $3, which is not loaded yet
	}})
	c.applyRoom(roomID, roomUpdate{Timeline: events(t,
		`{"type":"m.room.redaction","event_id":"$x","sender":"@bob:example.org","origin_server_ts":2000,"redacts":"$1","content":{}}`,
		`{"type":"m.room.message","event_id":"$f","sender":"@bob:example.org","origin_server_ts":2000,"content":{"msgtype":"m.text","body":"* fixed","m.new_content":{"msgtype":"m.text","body":"fixed"},"m.relates_to":{"rel_type":"m.replace","event_id":"$2"}}}`)})

	lateKey(t, c, sess, key)
	c.applyRoom(roomID, roomUpdate{Timeline: events(t,
		`{"type":"m.room.message","event_id":"$3","sender":"@bob:example.org","origin_server_ts":3000,"content":{"msgtype":"m.text","body":"typo"}}`)})

	got := c.Timeline(roomID.String())
	if len(got) != 3 {
		t.Fatalf("timeline: %+v", got)
	}
	if got[0].Kind != KindRedacted {
		t.Errorf("redacted message came back: %q", got[0].Body)
	}
	if got[1].Body != "fixed" {
		t.Errorf("edit of a message that decrypted late lost: %q", got[1].Body)
	}
	if got[2].Body != "fixed" {
		t.Errorf("late-decrypted edit of a message loaded later lost: %q", got[2].Body)
	}
}

func TestSenderDevicesFetchedOutsideLock(t *testing.T) {
	c := testClient(t)
	queries := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		queries++
		if c.mu.TryLock() {
			c.mu.Unlock()
		} else {
			t.Error("c.mu held during /keys/query")
		}
		_, _ = w.Write([]byte(`{"device_keys":{}}`))
	}))
	defer srv.Close()
	c.cli.HomeserverURL, _ = url.Parse(srv.URL)
	withMachine(t, c)
	sess, _ := olm.NewOutboundGroupSession()
	evts := []*event.Event{megolm(t, sess, "$1", "a"), megolm(t, sess, "$2", "b")}
	c.fetchSenderDevices(context.Background(), roomID, evts)
	c.fetchSenderDevices(context.Background(), roomID, evts)
	if queries != 1 {
		t.Errorf("%d key queries, want one per sender device and run", queries)
	}
}

func TestUntrustedSourceNotRefreshed(t *testing.T) {
	c := testClient(t)
	r := c.room(roomID)
	dev := &id.Device{UserID: "@bob:example.org", DeviceID: "BOB"}
	for _, info := range []event.MautrixInfo{
		{WasEncrypted: true, TrustState: id.TrustStateDeviceKeyMismatch, TrustSource: dev},
		{WasEncrypted: true, TrustState: id.TrustStateCrossSignedTOFU, TrustSource: dev, ForwardedKeys: true},
	} {
		evt := events(t, `{"type":"m.room.message","event_id":"$1","sender":"@bob:example.org","content":{"msgtype":"m.text","body":"hi"}}`)[0]
		parse(evt)
		evt.Mautrix = info
		if msg, _ := c.convert(r, evt); msg.DeviceID != "" {
			t.Errorf("trust %v forwarded %v: device %q kept, a refresh would trust it", info.TrustState, info.ForwardedKeys, msg.DeviceID)
		}
	}
}

func TestIncomingInRoomRequestFollowsRoom(t *testing.T) {
	c := testClient(t)
	c.vsyncer = mautrix.NewDefaultSyncer()
	req := events(t, `{"type":"m.room.message","event_id":"$req","room_id":"!r:example.org","sender":"@bob:example.org","content":{"msgtype":"m.key.verification.request","to":"@me:example.org","from_device":"X","methods":["m.sas.v1"]}}`)[0]
	parse(req)
	req.Timestamp = time.Now().UnixMilli()
	c.dispatchVerification(context.Background(), []*event.Event{req})
	if c.slide.verifyRoom != roomID {
		t.Errorf("verify room %q, want %q: sliding sync may drop the MAC", c.slide.verifyRoom, roomID)
	}
}

func TestStaleCrossSigningKeysNotLoaded(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway) // Offline: the stored keys decide
	}))
	defer srv.Close()
	c := testClient(t)
	c.cli.HomeserverURL, _ = url.Parse(srv.URL)
	withMachine(t, c)
	ctx := context.Background()
	old, _ := c.mach.GenerateCrossSigningKeys()
	if err := c.storeCrossSigningSecrets(ctx, old.Seeds()); err != nil {
		t.Fatal(err)
	}
	// Another device reset cross-signing: a new master key is published
	reset, _ := c.mach.GenerateCrossSigningKeys()
	if err := c.mach.CryptoStore.PutCrossSigningKey(ctx, c.cli.UserID, id.XSUsageMaster, reset.MasterKey.PublicKey()); err != nil {
		t.Fatal(err)
	}

	c.loadCrossSigningSecrets(ctx)
	pub, _ := c.mach.GetOwnCrossSigningPublicKeys(ctx)
	if c.mach.CrossSigningKeys != nil || pub == nil || pub.MasterKey != reset.MasterKey.PublicKey() {
		t.Error("stale cross-signing keys loaded: the session would still show verified")
	}
}

func TestKeyBackupUploadsInBatches(t *testing.T) {
	var puts []int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req mautrix.ReqKeyBackup
		_ = json.NewDecoder(r.Body).Decode(&req)
		puts = append(puts, len(req.Rooms[roomID].Sessions))
		_, _ = w.Write([]byte(`{"etag":"1","count":1}`))
	}))
	defer srv.Close()
	c := testClient(t)
	c.cli.HomeserverURL, _ = url.Parse(srv.URL)
	withMachine(t, c)
	ctx := context.Background()
	for range keyBackupBatch + 1 {
		sess, _ := olm.NewOutboundGroupSession()
		igs, err := crypto.NewInboundGroupSession("sender", "signing", roomID, sess.Key(), 0, 0, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.mach.CryptoStore.PutGroupSession(ctx, igs); err != nil {
			t.Fatal(err)
		}
	}
	c.backupKey, _ = backup.NewMegolmBackupKey()
	c.backupVer = "1"
	if err := c.uploadKeys(ctx); err != nil {
		t.Fatal(err)
	}
	if len(puts) != 2 || puts[0] != keyBackupBatch || puts[1] != 1 {
		t.Errorf("uploads %v, want %d then 1", puts, keyBackupBatch)
	}
}

func TestVerifyDeviceAsksOnlyThatDevice(t *testing.T) {
	var mu sync.Mutex
	var sentTo []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/sendToDevice/m.key.verification.request/") {
			var req mautrix.ReqSendToDevice
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			for device := range req.Messages["@me:example.org"] {
				sentTo = append(sentTo, device.String())
			}
			mu.Unlock()
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	msgs := make(chan any, 10)
	c := testClient(t)
	c.send = func(m any) { msgs <- m }
	c.cli.HomeserverURL, _ = url.Parse(srv.URL)
	withMachine(t, c)
	c.cli.Crypto = roomEncrypter{c: c}
	c.cli.Syncer = mautrix.NewDefaultSyncer()
	if err := c.initVerification(context.Background()); err != nil {
		t.Fatal(err)
	}

	txn, err := c.VerifyDevice(context.Background(), "OTHER")
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if len(sentTo) != 1 || sentTo[0] != "OTHER" {
		t.Fatalf("request sent to %v, want only OTHER", sentTo)
	}
	mu.Unlock()

	// The helper follows the request: their ready event moves it on
	c.dispatchVerification(context.Background(), []*event.Event{{
		Type:   event.ToDeviceVerificationReady,
		Sender: "@me:example.org",
		Content: event.Content{Parsed: &event.VerificationReadyEventContent{
			ToDeviceVerificationEvent: event.ToDeviceVerificationEvent{TransactionID: id.VerificationTransactionID(txn)},
			FromDevice:                "OTHER",
			Methods:                   []event.VerificationMethod{event.VerificationMethodSAS},
		}},
	}})
	select {
	case m := <-msgs:
		if v, ok := m.(VerifyMsg); !ok || v.Step != VerifyReady || v.DeviceID != "OTHER" || !v.SAS {
			t.Fatalf("got %+v, want ready from OTHER", m)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the helper did not take the ready event")
	}

	if _, err := c.VerifyDevice(context.Background(), "DEV"); err == nil {
		t.Error("asking this session itself must fail")
	}
}

func TestSenderDeviceWithoutSenderKey(t *testing.T) {
	c := testClient(t)
	var mu sync.Mutex
	var queried []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req mautrix.ReqQueryKeys
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		for user := range req.DeviceKeys {
			queried = append(queried, user.String())
		}
		mu.Unlock()
		_, _ = w.Write([]byte(`{"device_keys":{}}`))
	}))
	defer srv.Close()
	c.cli.HomeserverURL, _ = url.Parse(srv.URL)
	withMachine(t, c)
	sess, _ := olm.NewOutboundGroupSession()
	evt := megolm(t, sess, "$1", "hi")
	evt.Content.AsEncrypted().SenderKey = "" // As newer clients send it

	c.mu.Lock()
	c.applyRoom(roomID, roomUpdate{Timeline: []*event.Event{evt}})
	c.mu.Unlock()
	c.fetchSenderDevices(context.Background(), roomID, []*event.Event{evt})
	if len(queried) != 0 {
		t.Fatalf("queried %v without a room key to learn the sender key from", queried)
	}

	// The key arrives: its sender key finds the device
	lateKey(t, c, sess, sess.Key())
	mu.Lock()
	defer mu.Unlock()
	if len(queried) != 1 || queried[0] != "@bob:example.org" {
		t.Fatalf("queried %v, want @bob:example.org once", queried)
	}
}

// A MAS server (MSC4312): the reset passes with the UIA session alone once
// the user approved it on the account page.
func TestResetWithOAuthApproval(t *testing.T) {
	for _, stage := range []string{"m.oauth", "org.matrix.cross_signing_reset"} {
		t.Run(stage, func(t *testing.T) {
			var mu sync.Mutex
			approved, uploaded := false, false
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.HasSuffix(r.URL.Path, "/keys/device_signing/upload"):
					var req struct{ Auth map[string]any }
					_ = json.NewDecoder(r.Body).Decode(&req)
					mu.Lock()
					ok := approved && req.Auth["session"] == "S1" && len(req.Auth) == 1
					uploaded = uploaded || ok
					mu.Unlock()
					if !ok {
						w.WriteHeader(http.StatusUnauthorized)
						_, _ = w.Write([]byte(`{"session":"S1","flows":[{"stages":["` + stage + `"]}],"params":{"` + stage + `":{"url":"https://auth.example.org/account?action=org.matrix.cross_signing_reset"}}}`))
						return
					}
				case strings.HasSuffix(r.URL.Path, "/room_keys/version"):
					_, _ = w.Write([]byte(`{"version":"1"}`))
					return
				}
				_, _ = w.Write([]byte(`{}`))
			}))
			defer srv.Close()
			c := testClient(t)
			c.send = func(any) {}
			c.cli.HomeserverURL, _ = url.Parse(srv.URL)
			withMachine(t, c)

			var approve *NeedApprovalError
			err := c.ResetRecovery(context.Background(), "")
			if !errors.As(err, &approve) || approve.URL != "https://auth.example.org/account?action=org.matrix.cross_signing_reset" {
				t.Fatalf("got %v, want the approval URL", err)
			}
			mu.Lock()
			approved = true
			mu.Unlock()
			// The rest of the reset needs more server than this one fakes
			err = c.ResetRecovery(context.Background(), "")
			mu.Lock()
			defer mu.Unlock()
			if !uploaded || errors.As(err, &approve) {
				t.Fatalf("keys not uploaded with the approved session: %v", err)
			}
		})
	}
}

// hookStore runs hook before each device lookup.
type hookStore struct {
	crypto.Store
	hook func() error
}

func (h *hookStore) GetDevice(ctx context.Context, user id.UserID, device id.DeviceID) (*id.Device, error) {
	if err := h.hook(); err != nil {
		return nil, err
	}
	return h.Store.GetDevice(ctx, user, device)
}

func TestRefreshKeepsUnknownShields(t *testing.T) {
	c := testClient(t)
	withMachine(t, c)
	r := c.room(roomID)
	r.Timeline = []Message{{ID: "$1", Sender: "@bob:example.org", DeviceID: "BOB", Shield: ShieldVerified}}
	c.mach.CryptoStore = &hookStore{c.mach.CryptoStore, func() error {
		c.mu.Lock() // Sync brings a message meanwhile
		defer c.mu.Unlock()
		r.Timeline = append(r.Timeline, Message{ID: "$2", Sender: "@eve:example.org", DeviceID: "EVE", Shield: ShieldUnverified})
		return errors.New("database is locked")
	}}
	c.refreshShields(context.Background())
	if r.Timeline[0].Shield != ShieldVerified {
		t.Error("a failed lookup changed the shield")
	}
	if r.Timeline[1].Shield != ShieldUnverified {
		t.Error("the warning on a new message was cleared")
	}
}

func TestDeviceLookupTriedAgain(t *testing.T) {
	c := testClient(t)
	withMachine(t, c)
	queries := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		queries++
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"errcode":"M_UNKNOWN"}`))
	}))
	defer srv.Close()
	c.cli.HomeserverURL, _ = url.Parse(srv.URL)
	for range 2 {
		c.fetchSenderDevices(context.Background(), roomID, events(t, `{"type":"m.room.encrypted","event_id":"$e","sender":"@bob:example.org","content":{"algorithm":"m.megolm.v1.aes-sha2","sender_key":"abc","session_id":"s","ciphertext":"x"}}`))
	}
	if queries != 2 {
		t.Errorf("%d queries, want one per message until it works", queries)
	}
}

// The other side gives up while their MAC is held: we must hear about it.
func TestCancelIsNotHeld(t *testing.T) {
	c := testClient(t)
	step := func(kind event.Type) *event.Event { return &event.Event{ID: "$txn", Type: kind} }
	if !c.holdVerification(step(event.InRoomVerificationMAC)) {
		t.Fatal("MAC not held")
	}
	if c.holdVerification(step(event.InRoomVerificationCancel)) || len(c.heldVerify) != 0 {
		t.Error("the cancel is held too")
	}
}

// The room key must survive a resent membership event and nothing else.
func TestRoomKeyRotation(t *testing.T) {
	ctx := context.Background()
	member := func(eventID string, membership, prev event.Membership) *event.Event {
		evt := &event.Event{ID: id.EventID(eventID), RoomID: roomID, Type: event.StateMember,
			StateKey: new("@bob:example.org"),
			Content:  event.Content{Parsed: &event.MemberEventContent{Membership: membership}}}
		if prev != "" {
			evt.Unsigned.PrevContent = &event.Content{Parsed: &event.MemberEventContent{Membership: prev}}
		}
		return evt
	}
	for _, v2 := range []bool{false, true} {
		c := testClient(t)
		withMachine(t, c)
		store := c.mach.StateStore.(mautrix.StateStore)
		c.cli.StateStore = store
		if err := store.SetEncryptionEvent(ctx, roomID, &event.EncryptionEventContent{Algorithm: id.AlgorithmMegolmV1}); err != nil {
			t.Fatal(err)
		}
		var feed func(*event.Event)
		if v2 { // As the crypto helper hooks into the syncer
			c.setupSyncer()
			syncer := c.cli.Syncer.(v2Syncer)
			syncer.OnEventType(event.StateMember, c.mach.HandleMemberEvent)
			syncer.OnEvent(c.cli.StateStoreSyncHandler)
			feed = func(evt *event.Event) { syncer.Dispatch(ctx, evt) }
		} else {
			feed = func(evt *event.Event) { c.processCrypto(ctx, &ssResponse{}, []*event.Event{evt}) }
		}
		rotates := func(evt *event.Event) bool {
			err := c.mach.CryptoStore.AddOutboundGroupSession(ctx, &crypto.OutboundGroupSession{RoomID: roomID})
			if err != nil {
				t.Fatal(err)
			}
			feed(evt)
			sess, err := c.mach.CryptoStore.GetOutboundGroupSession(ctx, roomID)
			if err != nil {
				t.Fatal(err)
			}
			return sess == nil
		}
		for i, step := range []struct {
			id               string
			membership, prev event.Membership
			rotate           bool
		}{
			{"$join", "join", "", true},
			{"$join", "join", "", false}, // Sent again
			{"$name", "join", "join", false},
			{"$leave", "leave", "join", true},
			{"$leave", "leave", "", false},
			{"$rejoin", "join", "", true},
			{"$other", "join", "", true}, // Left and rejoined unseen
			{"$ban", "ban", "", true},
			{"$other", "join", "", true}, // State reset to an earlier event
			{"$kick", "leave", "", true},
			{"$invite", "invite", "", true},
			{"", "join", "", true},
			{"", "join", "", true}, // Without an ID nothing is known to be the same
		} {
			if got := rotates(member(step.id, step.membership, step.prev)); got != step.rotate {
				t.Errorf("v2=%v step %d %s %s: rotated %v, want %v", v2, i, step.id, step.membership, got, step.rotate)
			}
		}
	}
}

// A departure that only the member fetch shows must still rotate the room key.
func TestMemberFetchRotatesRoomKey(t *testing.T) {
	var chunk string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"chunk":[`+chunk+`]}`)
	}))
	defer srv.Close()
	member := func(user string) string {
		return `{"type":"m.room.member","room_id":"` + roomID.String() + `","state_key":"` + user + `","sender":"` + user + `","content":{"membership":"join"}}`
	}
	c := testClient(t)
	c.cli, _ = mautrix.NewClient(srv.URL, "@me:example.org", "tok")
	withMachine(t, c)
	c.cli.StateStore = c.mach.StateStore.(mautrix.StateStore)
	c.applyRoom(roomID, roomUpdate{})
	ctx, mach := t.Context(), c.mach

	rotates := func(members ...string) bool {
		t.Helper()
		chunk = strings.Join(members, ",")
		if err := mach.CryptoStore.AddOutboundGroupSession(ctx, &crypto.OutboundGroupSession{RoomID: roomID}); err != nil {
			t.Fatal(err)
		}
		if _, err := c.RoomInfo(ctx, roomID.String()); err != nil {
			t.Fatal(err)
		}
		sess, err := mach.CryptoStore.GetOutboundGroupSession(ctx, roomID)
		if err != nil {
			t.Fatal(err)
		}
		return sess == nil
	}
	me, bob := member("@me:example.org"), member("@bob:x")
	rotates(me, bob)
	if rotates(me, bob) {
		t.Error("rotated with the same members")
	}
	c.mach = nil // Crypto still starting: the stored list must keep bob
	rotates(me)
	c.mach = mach
	if !rotates(me) {
		t.Error("bob left and keeps the key")
	}
	if !rotates(me, bob) {
		t.Error("bob came back and gets no key")
	}
}
