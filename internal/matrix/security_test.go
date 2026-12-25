package matrix

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"git.punjwani.pm/Mattia/MxTUI/internal/config"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// secServer keeps account data, cross-signing keys and backup versions.
type secServer struct {
	sync.Mutex
	data     map[string]json.RawMessage
	signing  map[string]json.RawMessage
	device   json.RawMessage
	versions int
	fail     string // Answer 500 to a request on this path
}

func (s *secServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.Lock()
	defer s.Unlock()
	p := r.Method + " " + r.URL.Path
	if s.fail != "" && strings.HasSuffix(p, s.fail) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"errcode":"M_UNKNOWN","error":"hiccup"}`))
		return
	}
	reply := `{}`
	switch _, name, isData := strings.Cut(p, "/account_data/"); {
	case isData && r.Method == http.MethodPut:
		s.data[name], _ = io.ReadAll(r.Body)
	case isData && s.data[name] != nil:
		reply = string(s.data[name])
	case isData:
		w.WriteHeader(http.StatusNotFound)
		reply = `{"errcode":"M_NOT_FOUND"}`
	case strings.HasSuffix(p, "/keys/upload"):
		var up struct {
			DeviceKeys json.RawMessage `json:"device_keys"`
		}
		_ = json.NewDecoder(r.Body).Decode(&up)
		if up.DeviceKeys != nil {
			s.device = up.DeviceKeys
		}
		reply = `{"one_time_key_counts":{"signed_curve25519":100}}`
	case strings.HasSuffix(p, "/keys/device_signing/upload"):
		s.signing = nil
		_ = json.NewDecoder(r.Body).Decode(&s.signing)
	case strings.HasSuffix(p, "/keys/query"):
		out := map[string]any{"device_keys": map[string]any{"@me:example.org": map[string]any{"DEV": s.device}}}
		for _, name := range []string{"master_key", "self_signing_key", "user_signing_key"} {
			if s.signing != nil {
				out[name+"s"] = map[string]any{"@me:example.org": s.signing[name]}
			}
		}
		raw, _ := json.Marshal(out)
		reply = string(raw)
	case strings.HasSuffix(p, "POST /_matrix/client/v3/room_keys/version"):
		s.versions++
		reply = `{"version":"v` + string(rune('0'+s.versions)) + `"}`
	}
	_, _ = w.Write([]byte(reply))
}

func secClient(t *testing.T) (*Client, *secServer) {
	t.Helper()
	s := &secServer{data: map[string]json.RawMessage{}}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	c := testClient(t)
	c.send = func(any) {}
	c.cli.HomeserverURL, _ = url.Parse(srv.URL)
	withMachine(t, c)
	if err := c.mach.ShareKeys(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	return c, s
}

// Only "not found" means there is no backup: after any other error a new
// backup would overwrite the one copy of the old key.
func TestUnlockKeepsBackupOnError(t *testing.T) {
	c, s := secClient(t)
	ctx := context.Background()
	key, err := c.bootstrap(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	const name = "m.megolm_backup.v1"
	before := string(s.data[name])
	s.fail = "GET /_matrix/client/v3/user/@me:example.org/account_data/" + name
	if err := c.Unlock(ctx, key); err == nil {
		t.Error("the error of the server is hidden")
	}
	if string(s.data[name]) != before || s.versions != 1 {
		t.Error("one HTTP 500 replaced the key backup")
	}
	if !c.Security().Verified {
		t.Error("the session is verified, but the status does not say so")
	}

	s.fail = ""
	delete(s.data, name)
	if err := c.Unlock(ctx, key); err != nil || s.data[name] == nil {
		t.Errorf("no new backup without an old one: %v", err)
	}
}

// Once the new identity is published, a later error must not lose it.
func TestBootstrapKeepsIdentity(t *testing.T) {
	for _, fail := range []string{"POST /_matrix/client/v3/room_keys/version", "/account_data/m.cross_signing.master"} {
		c, s := secClient(t)
		s.fail = fail
		key, err := c.bootstrap(context.Background(), "")
		if err == nil {
			t.Fatal("error hidden")
		}
		if secret, _ := c.mach.CryptoStore.GetSecret(context.Background(), id.SecretXSMaster); secret == "" {
			t.Errorf("%s: the private master key is lost", fail)
		}
		if hasBackup := strings.Contains(fail, "room_keys"); hasBackup != (key != "") {
			t.Errorf("%s: recovery key %q", fail, key)
		}
	}
}

// A setup that failed halfway published our own keys: they must not stop the
// next try.
func TestSetupAgain(t *testing.T) {
	c, s := secClient(t)
	ctx := context.Background()
	s.fail = "/account_data/m.secret_storage.default_key"
	if err := c.SetupCrossSigning(ctx, "pw"); err == nil {
		t.Fatal("error hidden")
	}
	s.fail = ""
	if err := c.SetupCrossSigning(ctx, "pw"); err != nil {
		t.Fatal(err)
	}
	if !c.Security().Verified || s.versions != 1 {
		t.Errorf("verified %v, %d backups", c.Security().Verified, s.versions)
	}
}

// The password prompt can wait while another session does the setup.
func TestSetupKeepsOtherIdentity(t *testing.T) {
	c, s := secClient(t)
	ctx := context.Background()
	if has, _, err := c.ownStatus(ctx); has || err != nil {
		t.Fatal(has, err)
	}
	other := testClient(t)
	other.cli.HomeserverURL = c.cli.HomeserverURL
	withMachine(t, other)
	keys, err := other.mach.GenerateCrossSigningKeys()
	if err == nil {
		err = other.mach.PublishCrossSigningKeys(ctx, keys, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	before := string(s.signing["master_key"])
	if err := c.SetupCrossSigning(ctx, "pw"); err == nil {
		t.Error("setup ran although the account has keys")
	}
	if string(s.signing["master_key"]) != before {
		t.Error("the identity made elsewhere was replaced")
	}
	if !c.Security().CrossSigning {
		t.Error("the status still says the account has no keys")
	}
}

// A sync that stops halfway must get its room keys again after a restart.
func TestStopKeepsToDevice(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/versions"):
			_, _ = w.Write([]byte(`{"versions":["v1.11"]}`))
		case strings.HasSuffix(r.URL.Path, "/keys/upload"):
			_, _ = w.Write([]byte(`{"one_time_key_counts":{}}`))
		case strings.HasSuffix(r.URL.Path, "/sync"):
			<-r.Context().Done()
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()
	c, err := New(config.Account{Homeserver: srv.URL, UserID: "@a:b", DeviceID: "DEV", AccessToken: "x", PickleKey: "k"}, func(any) {})
	if err != nil {
		t.Fatal(err)
	}
	c.Start()
	defer c.Stop()
	waitFor(t, func() bool { c.mu.Lock(); defer c.mu.Unlock(); return c.crypto != nil })

	const withheld = `{"type":"m.room_key.withheld","sender":"@bob:b","content":{"algorithm":"m.megolm.v1.aes-sha2","room_id":"!r:b","session_id":"SESS","sender_key":"KEY","code":"m.unverified","reason":"no"}}`
	batch := func(ctx context.Context) {
		var resp ssResponse
		if err := json.Unmarshal([]byte(`{"pos":"p2","extensions":{"to_device":{"next_batch":"td2","events":[`+withheld+`]}}}`), &resp); err != nil {
			t.Fatal(err)
		}
		c.processCrypto(ctx, &resp, c.applySliding(&resp))
		c.advance(ctx, &resp)
	}
	c.slide.pos, c.slide.toDeviceSince = "p1", "td1"
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	batch(stopped)
	if c.slide.pos != "p1" || c.slide.toDeviceSince != "td1" {
		t.Errorf("tokens moved past a batch that was not stored: %s %s", c.slide.pos, c.slide.toDeviceSince)
	}
	batch(context.Background())
	if _, err := c.mach.CryptoStore.GetGroupSession(context.Background(), "!r:b", "SESS"); err == nil {
		t.Error("to-device event not stored")
	}
	if c.slide.pos != "p2" || c.slide.toDeviceSince != "td2" {
		t.Errorf("tokens did not move: %s %s", c.slide.pos, c.slide.toDeviceSince)
	}
}

// /sync v2: the token belongs to the batch and is saved with it.
func TestV2TokenAfterBatch(t *testing.T) {
	c := testClient(t)
	c.setupSyncer()
	resp := &mautrix.RespSync{NextBatch: "s2"}
	resp.Rooms.Join = map[id.RoomID]*mautrix.SyncJoinedRoom{roomID: {}}
	resp.Rooms.Join[roomID].Timeline.Events = []*event.Event{events(t, textEvent("$1", "bob", 1000, "hi", ""))[0]}
	c.nextBatch = "s1"
	_ = c.SaveNextBatch(context.Background(), "", "s2")
	if c.nextBatch != "s1" {
		t.Error("token saved before its batch was handled")
	}
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.cli.Syncer.ProcessResponse(stopped, resp, "s1"); err == nil || c.nextBatch != "s1" {
		t.Errorf("token %s saved although sync stopped halfway (%v)", c.nextBatch, err)
	}
	if err := c.cli.Syncer.ProcessResponse(context.Background(), resp, "s1"); err != nil || c.nextBatch != "s2" {
		t.Errorf("token %s after the batch (%v)", c.nextBatch, err)
	}
}
