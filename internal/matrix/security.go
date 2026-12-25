package matrix

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/crypto/backup"
	"maunium.net/go/mautrix/crypto/signatures"
	"maunium.net/go/mautrix/crypto/ssss"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// Cross-signing, secret storage (SSSS), the recovery key and the
// server-side key backup. The private keys live in the crypto store as
// secrets, so they survive restarts and our other verified devices can
// request them.

// ErrNeedPassword means the server wants the account password (user
// interactive auth) before it accepts new cross-signing keys.
var ErrNeedPassword = errors.New("the server asks for your account password")

// SecurityMsg is the encryption state of this session, for the header,
// the banner and the security popup.
type SecurityMsg struct {
	Ready        bool   // The Olm machine runs
	CrossSigning bool   // The account has cross-signing keys
	Verified     bool   // This device is signed by our self-signing key
	CanSign      bool   // We hold the private keys: can verify others
	Backup       string // Key backup version we upload to
	RecoveryKey  string // Set once, right after it was created: show it once
	NeedPassword bool   // First setup waits for the account password
	Err          string
}

// IdentityWarningMsg tells the UI that a verified user's keys changed.
type IdentityWarningMsg struct {
	UserID string
	Text   string
}

// setupSecurity runs once after the Olm machine starts: it loads our
// cross-signing keys, creates them on the first login of the account, and
// resumes the key backup.
func (c *Client) setupSecurity(ctx context.Context) {
	c.loadCrossSigningSecrets(ctx)
	hasKeys, _, err := c.ownStatus(ctx)
	if err != nil {
		c.sendSecurity(SecurityMsg{Ready: true, Err: err.Error()})
		return
	}
	if !hasKeys {
		key, err := c.bootstrap(ctx, "")
		switch {
		case errors.Is(err, ErrNeedPassword):
			c.sendSecurity(SecurityMsg{Ready: true, NeedPassword: true})
			return
		case key != "" && err != nil:
			log.Printf("[CRYPTO] Setup: %v", err)
		case err != nil:
			c.sendSecurity(SecurityMsg{Ready: true, Err: "cross-signing setup: " + err.Error()})
			return
		}
		c.mu.Lock()
		c.recoveryKey = key
		c.mu.Unlock()
	}
	if err := c.resumeBackup(ctx); err != nil {
		log.Printf("[CRYPTO] Key backup: %v", err)
	}
	c.sendStatus(ctx)
}

func (c *Client) sendSecurity(msg SecurityMsg) {
	c.mu.Lock()
	c.security = msg
	c.mu.Unlock()
	c.send(msg)
}

// ownStatus reports whether the account has cross-signing keys, and whether
// they signed this device.
func (c *Client) ownStatus(ctx context.Context) (hasKeys, verified bool, err error) {
	hasKeys, verified, err = c.mach.GetOwnVerificationStatus(ctx)
	if err != nil || hasKeys {
		return hasKeys, verified, err
	}
	// mautrix remembers "no keys" for the whole run, but another device may
	// have made them since
	keys, err := c.mach.GetCrossSigningPublicKeys(ctx, c.cli.UserID)
	if err != nil || keys == nil {
		return false, false, err
	}
	verified, err = c.mach.CryptoStore.IsKeySignedBy(ctx, c.cli.UserID, c.mach.OwnIdentity().SigningKey, c.cli.UserID, keys.SelfSigningKey)
	return true, verified, err
}

// sendStatus reports the current state. A fresh recovery key goes out once.
func (c *Client) sendStatus(ctx context.Context) {
	msg := SecurityMsg{Ready: true, Backup: string(c.mach.KeyBackupVersion())}
	var err error
	msg.CrossSigning, msg.Verified, err = c.ownStatus(ctx)
	if err != nil {
		msg.Err = err.Error()
	}
	msg.CanSign = c.mach.CrossSigningKeys != nil
	c.mu.Lock()
	msg.RecoveryKey, c.recoveryKey = c.recoveryKey, ""
	c.mu.Unlock()
	c.sendSecurity(msg)
}

// Security returns the last state sent to the UI.
func (c *Client) Security() SecurityMsg {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.security
}

// NeedApprovalError means the account's OAuth server (MAS) must approve
// the action in the browser: a cross-signing reset (MSC4312) or signing out
// another session (MSC4191). Retry once the user approved it.
type NeedApprovalError struct{ URL string }

func (e *NeedApprovalError) Error() string { return "approve it in your browser: " + e.URL }

// Unstable name of the m.oauth stage (MSC4312), still used by matrix.org.
const authTypeXSReset mautrix.AuthType = "org.matrix.cross_signing_reset"

// uia answers user interactive auth with the account password, or for an
// OAuth account with the session alone (MSC4312): that passes once the user
// approved the action at the URL it stores in approve.
func (c *Client) uia(password string, approve *string) mautrix.UIACallback {
	return func(resp *mautrix.RespUserInteractive) any {
		if password != "" {
			return &mautrix.ReqUIAuthLogin{
				BaseAuthData: mautrix.BaseAuthData{Type: mautrix.AuthTypePassword, Session: resp.Session},
				Identifier:   mautrix.UserIdentifier{Type: mautrix.IdentifierTypeUser, User: c.cli.UserID.String()},
				Password:     password,
			}
		}
		for _, stage := range []mautrix.AuthType{mautrix.AuthTypeOAuth, authTypeXSReset} {
			params, _ := resp.Params[stage].(map[string]any)
			if url, _ := params["url"].(string); url != "" && resp.HasSingleStageFlow(stage) {
				*approve = url
				return map[string]string{"session": resp.Session}
			}
		}
		return nil
	}
}

func isUIAError(err error) bool {
	var httpErr mautrix.HTTPError
	return errors.As(err, &httpErr) && httpErr.IsStatus(http.StatusUnauthorized)
}

// bootstrap creates new cross-signing keys, a new secret storage key and a
// new key backup, and verifies this device with them. It returns the
// recovery key, which the user must write down, also when only the backup
// failed: secret storage already uses it then.
func (c *Client) bootstrap(ctx context.Context, password string) (string, error) {
	// Publish first: mautrix's GenerateAndUploadCrossSigningKeys replaces
	// secret storage before the password check, and a wrong password then
	// leaves the old recovery key without the published keys.
	keys, err := c.mach.GenerateCrossSigningKeys()
	if err != nil {
		return "", err
	}
	var approve string
	err = c.mach.PublishCrossSigningKeys(ctx, keys, c.uia(password, &approve))
	if isUIAError(err) && approve != "" {
		return "", &NeedApprovalError{URL: approve}
	} else if isUIAError(err) {
		return "", ErrNeedPassword
	} else if err != nil {
		return "", err
	}
	// The account uses the new keys from here on: keep them before a later
	// step can fail
	if err := c.storeCrossSigningSecrets(ctx, keys.Seeds()); err != nil {
		return "", err
	}
	// Again: a key query sent before the upload makes mautrix drop them
	if err := c.importKeys(keys.Seeds()); err != nil {
		return "", err
	}
	if err := c.mach.SignOwnDevice(ctx, c.mach.OwnIdentity()); err != nil {
		return "", fmt.Errorf("sign this device: %w", err)
	}
	if err := c.mach.SignOwnMasterKey(ctx); err != nil {
		return "", fmt.Errorf("sign master key: %w", err)
	}
	ssssKey, err := c.mach.SSSS.GenerateAndUploadKey(ctx, "")
	if err != nil {
		return "", fmt.Errorf("secret storage key: %w", err)
	}
	// Also stores the public keys in the crypto store
	if err := c.mach.UploadCrossSigningKeysToSSSS(ctx, ssssKey, keys); err != nil {
		return "", fmt.Errorf("store cross-signing keys: %w", err)
	}
	if err := c.mach.SSSS.SetDefaultKeyID(ctx, ssssKey.ID); err != nil {
		return "", fmt.Errorf("secret storage key: %w", err)
	}
	if err := c.createBackup(ctx, ssssKey); err != nil {
		return ssssKey.RecoveryKey(), fmt.Errorf("key backup: %w", err)
	}
	return ssssKey.RecoveryKey(), nil
}

// SetupCrossSigning retries the first setup with the account password. It
// may have waited for hours: another device can have done the setup since.
func (c *Client) SetupCrossSigning(ctx context.Context, password string) error {
	if c.refs().mach == nil {
		return errNoCrypto
	}
	if _, err := c.mach.FetchKeys(ctx, []id.UserID{c.cli.UserID}, true); err != nil {
		return err
	}
	keys, err := c.mach.CryptoStore.GetCrossSigningKeys(ctx, c.cli.UserID)
	if err != nil {
		return err
	}
	// With the private keys here, it was our own try that failed halfway
	if len(keys) > 0 && c.mach.CrossSigningKeys == nil {
		c.sendStatus(ctx)
		return errors.New("another session set up encryption already: verify this session with it or with the recovery key")
	}
	return c.ResetRecovery(ctx, password)
}

// ResetRecovery replaces the cross-signing keys, the recovery key and the
// key backup. Other users must verify us again afterwards.
func (c *Client) ResetRecovery(ctx context.Context, password string) error {
	if c.refs().mach == nil {
		return errNoCrypto
	}
	old, _ := c.mach.GetOwnCrossSigningPublicKeys(ctx)
	key, err := c.bootstrap(ctx, password)
	if key == "" {
		return err
	}
	if old != nil {
		// Users we verified with the old keys are not verified anymore
		for _, k := range []id.Ed25519{old.MasterKey, old.SelfSigningKey, old.UserSigningKey} {
			if _, err := c.mach.CryptoStore.DropSignaturesByKey(ctx, c.cli.UserID, k); err != nil {
				log.Printf("[CRYPTO] Drop old signatures: %v", err)
			}
		}
	}
	c.mu.Lock()
	c.recoveryKey = key
	c.mu.Unlock()
	c.sendStatus(ctx)
	go c.refreshShields(context.Background())
	return err
}

// ssssKey parses a recovery key or passphrase for the default secret storage key.
func (c *Client) ssssKey(ctx context.Context, input string) (*ssss.Key, error) {
	keyID, keyData, err := c.mach.SSSS.GetDefaultKeyData(ctx)
	if err != nil {
		return nil, fmt.Errorf("no secret storage on this account: %w", err)
	}
	input = strings.TrimSpace(input)
	key, err := keyData.VerifyRecoveryKey(keyID, input)
	if err != nil && keyData.Passphrase != nil {
		key, err = keyData.VerifyPassphrase(keyID, input)
	}
	if errors.Is(err, ssss.ErrUnverifiableKey) {
		err = nil // Old key without a MAC: use it unverified, as mautrix does
	}
	if err != nil {
		return nil, errors.New("wrong recovery key or passphrase")
	}
	return key, nil
}

// Unlock verifies this device with the recovery key or passphrase: it
// loads the cross-signing keys from secret storage, signs this device and
// restores the key backup.
func (c *Client) Unlock(ctx context.Context, input string) error {
	if c.refs().mach == nil {
		return errNoCrypto
	}
	key, err := c.ssssKey(ctx, input)
	if err != nil {
		return err
	}
	if err := c.mach.FetchCrossSigningKeysFromSSSS(ctx, key); err != nil {
		return fmt.Errorf("load cross-signing keys: %w", err)
	}
	keys := c.mach.CrossSigningKeys
	if keys == nil { // A key query of the sync loop just found newer ones
		return errors.New("the cross-signing keys changed, try again")
	}
	if err := c.storeCrossSigningSecrets(ctx, keys.Seeds()); err != nil {
		return err
	}
	if err := c.mach.SignOwnDevice(ctx, c.mach.OwnIdentity()); err != nil {
		return fmt.Errorf("sign this device: %w", err)
	}
	if err := c.mach.SignOwnMasterKey(ctx); err != nil {
		return fmt.Errorf("sign master key: %w", err)
	}

	err = c.unlockBackup(ctx, key)
	c.sendStatus(ctx) // Verified, also when the backup failed
	go c.refreshShields(context.Background())
	return err
}

// unlockBackup restores the key backup with its key from secret storage.
// Without one it creates a backup, which the recovery key then unlocks. Any
// other error stops: a new backup would overwrite the key of the old one.
func (c *Client) unlockBackup(ctx context.Context, key *ssss.Key) error {
	var enc ssss.EncryptedAccountDataEventContent
	err := c.cli.GetAccountData(ctx, event.AccountDataMegolmBackupKey.Type, &enc)
	if errors.Is(err, mautrix.MNotFound) || err == nil && len(enc.Encrypted) == 0 {
		if err := c.createBackup(ctx, key); err != nil {
			return fmt.Errorf("key backup: %w", err)
		}
		return nil
	}
	var raw []byte
	if err == nil {
		raw, err = enc.Decrypt(event.AccountDataMegolmBackupKey.Type, key)
	}
	if err == nil {
		err = c.restoreBackup(ctx, raw)
	}
	if err != nil {
		return fmt.Errorf("restore key backup: %w", err)
	}
	return nil
}

func (c *Client) storeCrossSigningSecrets(ctx context.Context, seeds crypto.CrossSigningSeeds) error {
	for name, seed := range map[id.Secret][]byte{
		id.SecretXSMaster:      seeds.MasterKey,
		id.SecretXSSelfSigning: seeds.SelfSigningKey,
		id.SecretXSUserSigning: seeds.UserSigningKey,
	} {
		if err := c.mach.CryptoStore.PutSecret(ctx, name, base64.RawStdEncoding.EncodeToString(seed)); err != nil {
			return err
		}
	}
	return nil
}

// loadCrossSigningSecrets restores our private cross-signing keys after a
// restart. Missing keys are fine: the device is not verified yet.
func (c *Client) loadCrossSigningSecrets(ctx context.Context) {
	var seeds [3][]byte
	for i, name := range []id.Secret{id.SecretXSMaster, id.SecretXSSelfSigning, id.SecretXSUserSigning} {
		secret, err := c.mach.CryptoStore.GetSecret(ctx, name)
		if err != nil || secret == "" {
			return
		}
		if seeds[i], err = decodeSecret(secret); err != nil {
			return
		}
	}
	// A reset on another device may have replaced them while we were away.
	// Check before the import: it caches the public keys, and the cache
	// would keep this session verified.
	if _, err := c.mach.FetchKeys(ctx, []id.UserID{c.cli.UserID}, true); err != nil {
		log.Printf("[CRYPTO] Fetch own keys: %v", err) // Offline: compare with the stored keys
	}
	keys, _ := c.mach.CryptoStore.GetCrossSigningKeys(ctx, c.cli.UserID)
	if master, ok := keys[id.XSUsageMaster]; ok && master.Key != seedPublicKey(seeds[0]) {
		return
	}
	err := c.importKeys(crypto.CrossSigningSeeds{MasterKey: seeds[0], SelfSigningKey: seeds[1], UserSigningKey: seeds[2]})
	if err != nil {
		log.Printf("[CRYPTO] Load cross-signing keys: %v", err)
	}
}

// importKeys holds c.mu, as decrypting does: the Olm machine reads its
// cross-signing keys without a lock of its own.
func (c *Client) importKeys(seeds crypto.CrossSigningSeeds) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.mach.ImportCrossSigningKeys(seeds)
}

func seedPublicKey(seed []byte) id.Ed25519 {
	return id.Ed25519(base64.RawStdEncoding.EncodeToString(ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)))
}

func backupPublicKey(key *backup.MegolmBackupKey) id.Ed25519 {
	return id.Ed25519(base64.RawStdEncoding.EncodeToString(key.PublicKey().Bytes()))
}

func decodeSecret(secret string) ([]byte, error) {
	return base64.RawStdEncoding.DecodeString(strings.TrimRight(secret, "="))
}

// requestSecrets asks our verified devices for the private keys after
// this device was verified by one of them.
func (c *Client) requestSecrets(ctx context.Context) {
	// Stored secrets can be stale after a reset elsewhere: only take keys
	// that match the published ones
	published, _ := c.mach.CryptoStore.GetCrossSigningKeys(ctx, c.cli.UserID)
	usages := []id.CrossSigningUsage{id.XSUsageMaster, id.XSUsageSelfSigning, id.XSUsageUserSigning}
	var seeds [3][]byte
	for i, name := range []id.Secret{id.SecretXSMaster, id.SecretXSSelfSigning, id.SecretXSUserSigning} {
		err := c.mach.GetOrRequestSecret(ctx, name, func(secret string) (bool, error) {
			seed, err := decodeSecret(secret)
			if err != nil || len(seed) != ed25519.SeedSize {
				return false, nil
			}
			want, known := published[usages[i]]
			if known && seedPublicKey(seed) != want.Key {
				return false, nil
			}
			seeds[i] = seed
			return true, nil
		}, 30*time.Second)
		if err != nil {
			log.Printf("[CRYPTO] Request secret %s: %v", name, err)
			return
		}
	}
	keys := crypto.CrossSigningSeeds{MasterKey: seeds[0], SelfSigningKey: seeds[1], UserSigningKey: seeds[2]}
	if err := c.importKeys(keys); err != nil {
		log.Printf("[CRYPTO] Import cross-signing keys: %v", err)
	} else if err := c.storeCrossSigningSecrets(ctx, keys); err != nil {
		log.Printf("[CRYPTO] Store cross-signing keys: %v", err)
	} else if err := c.mach.SignOwnDevice(ctx, c.mach.OwnIdentity()); err != nil {
		// The other device signed us too; this only spares a key fetch
		log.Printf("[CRYPTO] Sign this device: %v", err)
	}

	info, err := c.cli.GetKeyBackupLatestVersion(ctx)
	if err != nil {
		log.Printf("[CRYPTO] Key backup: %v", err)
		return
	}
	var raw []byte
	err = c.mach.GetOrRequestSecret(ctx, id.SecretMegolmBackupV1, func(secret string) (bool, error) {
		decoded, err := decodeSecret(secret)
		if err != nil {
			return false, nil
		}
		key, err := backup.MegolmBackupKeyFromBytes(decoded)
		if err != nil || backupPublicKey(key) != info.AuthData.PublicKey {
			return false, nil
		}
		raw = decoded
		return true, nil
	}, 30*time.Second)
	if err != nil {
		log.Printf("[CRYPTO] Request backup key: %v", err)
		return
	}
	if err := c.restoreBackup(ctx, raw); err != nil {
		log.Printf("[CRYPTO] Restore key backup: %v", err)
	}
}

// --- Key backup ---

// createBackup makes a new backup version, stores its private key in
// secret storage and in the crypto store, and uploads all room keys.
func (c *Client) createBackup(ctx context.Context, ssssKey *ssss.Key) error {
	key, err := backup.NewMegolmBackupKey()
	if err != nil {
		return err
	}
	auth, err := c.backupAuthData(key)
	if err != nil {
		return err
	}
	resp, err := c.cli.CreateKeyBackupVersion(ctx, &mautrix.ReqRoomKeysVersionCreate[backup.MegolmAuthData]{
		Algorithm: id.KeyBackupAlgorithmMegolmBackupV1,
		AuthData:  auth,
	})
	if err != nil {
		return err
	}
	if err := c.mach.SSSS.SetEncryptedAccountData(ctx, event.AccountDataMegolmBackupKey, key.Bytes(), ssssKey); err != nil {
		return err
	}
	if err := c.mach.CryptoStore.PutSecret(ctx, id.SecretMegolmBackupV1, base64.RawStdEncoding.EncodeToString(key.Bytes())); err != nil {
		return err
	}
	if err := c.mach.SetKeyBackupVersion(ctx, resp.Version); err != nil {
		return err
	}
	c.startBackup(key, resp.Version)
	return nil
}

// backupAuthData signs the backup public key with this device and, when
// we hold it, our master key, so other devices trust the backup.
func (c *Client) backupAuthData(key *backup.MegolmBackupKey) (backup.MegolmAuthData, error) {
	auth := backup.MegolmAuthData{PublicKey: id.Ed25519(base64.RawStdEncoding.EncodeToString(key.PublicKey().Bytes()))}
	deviceSig, err := c.mach.GetAccount().SignJSON(auth)
	if err != nil {
		return auth, err
	}
	sigs := signatures.NewSingleSignature(c.cli.UserID, id.KeyAlgorithmEd25519, c.cli.DeviceID.String(), deviceSig)
	if xs := c.mach.CrossSigningKeys; xs != nil {
		masterSig, err := xs.MasterKey.SignJSON(auth)
		if err != nil {
			return auth, err
		}
		sigs[c.cli.UserID][id.NewKeyID(id.KeyAlgorithmEd25519, xs.MasterKey.PublicKey().String())] = masterSig
	}
	auth.Signatures = sigs
	return auth, nil
}

// restoreBackup downloads all room keys from the latest backup and keeps
// uploading new keys to it.
func (c *Client) restoreBackup(ctx context.Context, raw []byte) error {
	key, err := backup.MegolmBackupKeyFromBytes(raw)
	if err != nil {
		return err
	}
	if err := c.mach.CryptoStore.PutSecret(ctx, id.SecretMegolmBackupV1, base64.RawStdEncoding.EncodeToString(raw)); err != nil {
		return err
	}
	version, err := c.mach.DownloadAndStoreLatestKeyBackup(ctx, key)
	if err != nil {
		return err
	}
	if version == "" {
		return nil
	}
	if err := c.mach.SetKeyBackupVersion(ctx, version); err != nil {
		return err
	}
	c.startBackup(key, version)
	return nil
}

// resumeBackup restarts uploads after a restart, when we hold the key of
// the server's current backup.
func (c *Client) resumeBackup(ctx context.Context) error {
	secret, err := c.mach.CryptoStore.GetSecret(ctx, id.SecretMegolmBackupV1)
	if err != nil || secret == "" {
		return err
	}
	raw, err := decodeSecret(secret)
	if err != nil {
		return err
	}
	key, err := backup.MegolmBackupKeyFromBytes(raw)
	if err != nil {
		return err
	}
	info, err := c.mach.GetAndVerifyLatestKeyBackupVersion(ctx, key)
	if err != nil || info == nil {
		return err
	}
	if info.AuthData.PublicKey != backupPublicKey(key) {
		// A reset elsewhere made a backup with a key we do not hold
		return c.mach.SetKeyBackupVersion(ctx, "")
	}
	if info.Version != c.mach.KeyBackupVersion() {
		// The backup changed elsewhere: a reset on another device
		if err := c.restoreBackup(ctx, raw); err != nil {
			return err
		}
		return nil
	}
	c.startBackup(key, info.Version)
	return nil
}

// startBackup runs the upload loop once per session. The key and version go
// together: keys uploaded to a version with another key are lost.
func (c *Client) startBackup(key *backup.MegolmBackupKey, version id.KeyBackupVersion) {
	c.mu.Lock()
	c.backupKey, c.backupVer = key, version
	start := c.backupWake == nil
	if start {
		c.backupWake = make(chan struct{}, 1)
	}
	wake := c.backupWake
	c.mu.Unlock()
	if start {
		go c.backupLoop(wake)
	}
	c.backupSoon()
}

// backupSoon wakes the upload loop, for example when a room key arrives.
func (c *Client) backupSoon() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.backupWake != nil {
		select {
		case c.backupWake <- struct{}{}:
		default:
		}
	}
}

// backupLoop uploads room keys that are not in the current backup yet.
// ponytail: one goroutine for the process lifetime, after logout it idles.
func (c *Client) backupLoop(wake chan struct{}) {
	for range wake {
		time.Sleep(2 * time.Second) // Batch the keys of one sync
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		if err := c.uploadKeys(ctx); err != nil {
			log.Printf("[CRYPTO] Key backup upload: %v", err)
		}
		cancel()
	}
}

func (c *Client) uploadKeys(ctx context.Context) error {
	c.mu.Lock()
	key, version := c.backupKey, c.backupVer
	c.mu.Unlock()
	if key == nil || version == "" {
		return nil
	}
	sessions, err := c.mach.CryptoStore.GetGroupSessionsWithoutKeyBackupVersion(ctx, version).AsList()
	if err != nil || len(sessions) == 0 {
		return err
	}

	// In batches: one request with every key of a big account is too large
	for batch := range slices.Chunk(sessions, keyBackupBatch) {
		req := &mautrix.ReqKeyBackup{Rooms: map[id.RoomID]mautrix.ReqRoomKeyBackup{}}
		done := map[id.RoomID][]id.SessionID{}
		for _, sess := range batch {
			data, err := backupSessionData(key, sess)
			if err != nil {
				log.Printf("[CRYPTO] Back up session %s: %v", sess.ID(), err)
				continue
			}
			room, ok := req.Rooms[sess.RoomID]
			if !ok {
				room = mautrix.ReqRoomKeyBackup{Sessions: map[id.SessionID]mautrix.ReqKeyBackupData{}}
				req.Rooms[sess.RoomID] = room
			}
			room.Sessions[sess.ID()] = data
			done[sess.RoomID] = append(done[sess.RoomID], sess.ID())
		}
		if _, err := c.cli.PutKeysInBackup(ctx, version, req); err != nil {
			return err
		}
		if err := c.mach.CryptoStore.MarkGroupSessionsBackedUp(ctx, version, done); err != nil {
			return err
		}
	}
	return nil
}

// Room keys per key backup upload request.
const keyBackupBatch = 200

func backupSessionData(key *backup.MegolmBackupKey, sess *crypto.InboundGroupSession) (mautrix.ReqKeyBackupData, error) {
	first := sess.Internal.FirstKnownIndex()
	exported, err := sess.Internal.Export(first)
	if err != nil {
		return mautrix.ReqKeyBackupData{}, err
	}
	chain := sess.ForwardingChains
	if chain == nil {
		chain = []string{} // The spec wants an array, not null
	}
	enc, err := backup.EncryptSessionData(key, backup.MegolmSessionData{
		Algorithm:          id.AlgorithmMegolmV1,
		ForwardingKeyChain: chain,
		SenderClaimedKeys:  backup.SenderClaimedKeys{Ed25519: sess.SigningKey},
		SenderKey:          sess.SenderKey,
		SessionKey:         string(exported),
		SharedHistory:      sess.SharedHistory,
	})
	if err != nil {
		return mautrix.ReqKeyBackupData{}, err
	}
	raw, err := json.Marshal(map[string]string{ // v1 encoding/json skips the v2 marshalers of mautrix
		"ciphertext": base64.RawStdEncoding.EncodeToString(enc.Ciphertext),
		"ephemeral":  base64.RawStdEncoding.EncodeToString(enc.Ephemeral.Bytes()),
		"mac":        base64.RawStdEncoding.EncodeToString(enc.MAC),
	})
	if err != nil {
		return mautrix.ReqKeyBackupData{}, err
	}
	return mautrix.ReqKeyBackupData{
		FirstMessageIndex: int(first),
		ForwardedCount:    len(sess.ForwardingChains),
		IsVerified:        sess.KeySource == id.KeySourceDirect,
		SessionData:       raw,
	}, nil
}
