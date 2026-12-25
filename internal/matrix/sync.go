package matrix

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto/cryptohelper"
)

const slidingFeature = "org.matrix.simplified_msc3575"

var errSlidingUnsupported = errors.New("sliding sync unsupported")

// Start runs the sync loop in the background until Stop or Logout.
// Sliding sync (MSC4186) when the server offers it, /sync v2 otherwise.
func (c *Client) Start() {
	ctx, cancel := context.WithCancel(context.Background())
	c.stopSync = cancel
	c.syncDone = make(chan struct{})
	c.loadState()
	c.setupSyncer()
	if dir, err := openedDir(); err == nil {
		_ = os.RemoveAll(dir) // Files opened in the last run
	}
	helper, cryptoErr := c.openCrypto(ctx)
	go c.forward(ctx)
	go c.autosave(ctx)
	go c.presenceLoop(ctx)
	go func() {
		defer close(c.syncDone)
		sliding := c.supportsSliding(ctx)
		if ctx.Err() != nil {
			return
		}
		c.startCrypto(ctx, helper, cryptoErr)
		if sliding {
			if err := c.runSliding(ctx); !errors.Is(err, errSlidingUnsupported) {
				return
			}
		}
		c.runV2(ctx)
	}()
}

// Stop ends sync, saves the room state and closes the crypto store.
// Safe to call more than once and from several goroutines (quit during logout).
func (c *Client) Stop() {
	c.mu.Lock()
	stop := c.stopSync
	c.stopSync = nil
	c.mu.Unlock()
	if stop == nil {
		return
	}
	stop()
	select {
	case <-c.syncDone:
		if c.db != nil {
			_ = c.db.Close()
		}
	case <-time.After(5 * time.Second):
		// Still running: leave the crypto store open, the process exits soon
		log.Printf("[SYNC] Sync loop did not stop in time")
	}
	if err := c.saveState(); err != nil {
		log.Printf("[SYNC] Could not save state: %v", err)
	}
}

// autosave writes the state file while sync runs, so a crash loses little.
func (c *Client) autosave(ctx context.Context) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		c.mu.Lock()
		dirty := c.dirty
		c.mu.Unlock()
		if dirty {
			if err := c.saveState(); err != nil {
				log.Printf("[SYNC] Could not save state: %v", err)
			}
		}
	}
}

// startCrypto loads the Olm machine. Without it sync still runs, and sliding
// sync does not request to-device messages, which would be lost.
// ponytail: /sync v2 always delivers them, so without crypto v2 drops room
// keys; and a failed start (offline) stays off until restart. Retry the
// init in the sync loop if this shows up in practice.
func (c *Client) startCrypto(ctx context.Context, helper *cryptohelper.CryptoHelper, err error) {
	if err == nil {
		// Loads or creates the Olm account and uploads its keys
		if err = helper.Init(ctx); err != nil {
			err = fmt.Errorf("crypto: %w", err)
		}
	}
	if err != nil {
		log.Printf("[CRYPTO] %v", err)
		c.mu.Lock()
		c.cryptoErr = "encryption unavailable: " + err.Error()
		c.emit()
		c.mu.Unlock()
		return
	}
	mach := helper.Machine()
	mach.SessionReceived = c.onSessionReceived
	mach.DisableDecryptKeyFetching = true // Decrypting runs under c.mu: see fetchSenderDevices
	// Send reads cli.Crypto only after it saw c.crypto
	c.mu.Lock()
	c.cli.Crypto = roomEncrypter{CryptoHelper: helper, c: c}
	c.crypto, c.mach = helper, mach
	c.slide.crypto = true
	c.mu.Unlock()

	if err := c.initVerification(ctx); err != nil {
		log.Printf("[CRYPTO] Verification: %v", err)
	}
	c.afterV2Crypto()
	c.retryAllUTD()
	go c.setupSecurity(ctx)
}

// supportsSliding asks /versions, retrying while offline.
// MXTUI_SYNC_V2=1 forces the fallback, for debugging servers.
func (c *Client) supportsSliding(ctx context.Context) bool {
	if os.Getenv("MXTUI_SYNC_V2") == "1" {
		return false
	}
	backoff := time.Second
	for {
		versions, err := c.cli.Versions(ctx)
		if err == nil {
			return versions.UnstableFeatures[slidingFeature]
		}
		if ctx.Err() != nil {
			return false
		}
		c.setMode(ModeOffline, err.Error())
		if !sleep(ctx, backoff) {
			return false
		}
		backoff = min(backoff*2, 30*time.Second)
	}
}

// sessionExpired stops sync for good when the server rejects the token.
// Retrying cannot help; the user has to log in again.
func sessionExpired(c *Client, err error) bool {
	if errCode(err) != mautrix.MUnknownToken.ErrCode {
		return false
	}
	c.setMode(ModeOffline, "session expired: log out and log in again")
	return true
}

func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

func errCode(err error) string {
	var httpErr mautrix.HTTPError
	if errors.As(err, &httpErr) && httpErr.RespError != nil {
		return httpErr.RespError.ErrCode
	}
	return ""
}

func statusCode(err error) int {
	var httpErr mautrix.HTTPError
	if errors.As(err, &httpErr) && httpErr.Response != nil {
		return httpErr.Response.StatusCode
	}
	return 0
}
