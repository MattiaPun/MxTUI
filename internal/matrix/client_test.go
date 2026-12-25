package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"git.punjwani.pm/Mattia/MxTUI/internal/config"
	"maunium.net/go/mautrix/oauth"
)

func TestSSOLogin(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"flows":[{"type":"m.login.sso"},{"type":"m.login.token"}]}`))
			return
		}
		var req struct{ Type, Token string }
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Type != "m.login.token" || req.Token != "tok123" {
			http.Error(w, `{"errcode":"M_FORBIDDEN"}`, http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`{"user_id":"@alice:example.org","device_id":"DEV","access_token":"secret"}`))
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s, err := StartSSO(ctx, srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s.URL(), "redirectUrl=http%3A%2F%2F127.0.0.1") {
		t.Fatalf("redirect URL missing loopback: %s", s.URL())
	}

	// The browser lands on the loopback listener with the token
	resp, err := http.Get("http://" + s.ln.Addr().String() + s.path + "?loginToken=tok123")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	acc, err := s.Wait(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if acc.UserID != "@alice:example.org" || acc.AccessToken != "secret" || acc.DeviceID != "DEV" || acc.PickleKey == "" {
		t.Fatalf("bad account: %+v", acc)
	}
}

func TestSessionExpiredStopsSliding(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"errcode":"M_UNKNOWN_TOKEN","error":"gone"}`))
	}))
	defer srv.Close()

	c, err := New(config.Account{Homeserver: srv.URL, UserID: "@a:b", AccessToken: "x"}, func(any) {})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- c.runSliding(context.Background()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("sync kept retrying a dead token")
	}
	if c.mode != ModeOffline || !strings.Contains(c.lastErr, "session expired") {
		t.Fatalf("mode %q err %q", c.mode, c.lastErr)
	}
}

func TestResolveHomeserverWellKnown(t *testing.T) {
	found := true
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/matrix/client" || !found {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"m.homeserver":{"base_url":"https://matrix.example.org/"}}`))
	}))
	defer srv.Close()
	old := wellKnownClient
	wellKnownClient = srv.Client()
	defer func() { wellKnownClient = old }()

	server := strings.TrimPrefix(srv.URL, "https://")
	ctx := context.Background()
	if hs, err := ResolveHomeserver(ctx, "", "@alice:"+server); err != nil || hs != "https://matrix.example.org" {
		t.Fatalf("well-known: %q %v", hs, err)
	}
	found = false
	if hs, err := ResolveHomeserver(ctx, "", "@alice:"+server); err != nil || hs != "https://"+server {
		t.Fatalf("no well-known: %q %v", hs, err)
	}
	if hs, _ := ResolveHomeserver(ctx, "example.org/", "@alice:other"); hs != "https://example.org" {
		t.Fatalf("explicit: %q", hs)
	}
	if _, err := ResolveHomeserver(ctx, "", "alice"); err == nil {
		t.Fatal("bare localpart without homeserver must fail")
	}
}

func TestStateRoundTrip(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	acc := config.Account{Homeserver: "http://hs", UserID: "@a:hs", DeviceID: "DEV", AccessToken: "x"}
	c, err := New(acc, func(any) {})
	if err != nil {
		t.Fatal(err)
	}
	r := c.room("!r:hs")
	r.Name = "dev"
	for i := range savedTimeline + 5 {
		r.Timeline = append(r.Timeline, Message{ID: fmt.Sprint(i)})
	}
	r.PrevBatch = "old"
	c.slide.pos, c.slide.toDeviceSince, c.nextBatch = "p1", "td1", "nb1"
	if err := c.saveState(); err != nil {
		t.Fatal(err)
	}

	c2, _ := New(acc, func(any) {})
	c2.loadState()
	got := c2.rooms["!r:hs"]
	if got == nil || got.Name != "dev" || len(got.Timeline) != savedTimeline || got.Timeline[0].ID != "5" || got.PrevBatch != "" {
		t.Fatalf("room not restored: %+v", got)
	}
	if c2.slide.pos != "p1" || c2.slide.toDeviceSince != "td1" || c2.nextBatch != "nb1" {
		t.Fatal("tokens not restored")
	}

	// Another device's state is ignored
	acc.DeviceID = "OTHER"
	c3, _ := New(acc, func(any) {})
	c3.loadState()
	if len(c3.rooms) != 0 || c3.slide.pos != "" {
		t.Fatal("foreign state loaded")
	}

	if err := WipeLocalState(); err != nil {
		t.Fatal(err)
	}
	c4, _ := New(config.Account{Homeserver: "http://hs", UserID: "@a:hs", DeviceID: "DEV"}, func(any) {})
	c4.loadState()
	if len(c4.rooms) != 0 {
		t.Fatal("state survived wipe")
	}
}

func TestSlidingExtensionsNeedCrypto(t *testing.T) {
	s := slidingState{}
	if req := s.request(); req.Extensions.ToDevice != nil || req.Extensions.AccountData == nil {
		t.Fatal("to_device requested without crypto")
	}
	s.crypto, s.toDeviceSince = true, "t5"
	if req := s.request(); req.Extensions.ToDevice == nil || req.Extensions.ToDevice.Since != "t5" || req.Extensions.E2EE == nil {
		t.Fatal("crypto extensions missing")
	}
}

func TestPendingEchoNotSaved(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	acc := config.Account{Homeserver: "http://hs", UserID: "@a:hs", DeviceID: "DEV", AccessToken: "x"}
	c, _ := New(acc, func(any) {})
	r := c.room("!r:hs")
	r.Timeline = []Message{{ID: "$1"}, {ID: "txn", Pending: true}}
	if err := c.saveState(); err != nil {
		t.Fatal(err)
	}
	c2, _ := New(acc, func(any) {})
	c2.loadState()
	if got := c2.rooms["!r:hs"].Timeline; len(got) != 1 || got[0].ID != "$1" {
		t.Errorf("restored %+v, want the pending echo dropped", got)
	}
	if len(r.Timeline) != 2 {
		t.Error("saving changed the live timeline")
	}
}

// Run with -race: crypto starts on the sync goroutine while the UI joins a
// room, and mautrix reads cli.StateStore unlocked in JoinRoom.
func TestJoinWhileCryptoStarts(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/versions"):
			_, _ = w.Write([]byte(`{"versions":["v1.11"]}`))
		case strings.Contains(r.URL.Path, "/join/"):
			_, _ = w.Write([]byte(`{"room_id":"!r:b"}`))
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
	if _, err := c.Join(context.Background(), "!r:b"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.crypto != nil
	})
}

// OAuth accounts sign out other sessions on the account page (MSC4191).
func TestSignOutOnAccountPage(t *testing.T) {
	for _, tc := range []struct{ meta, want string }{
		{`{"account_management_uri":"https://auth.example.org/account?x=1","account_management_actions_supported":["org.matrix.session_end","org.matrix.device_delete"]}`,
			"https://auth.example.org/account?action=org.matrix.device_delete&device_id=PHONE&x=1"},
		{`{"org.matrix.msc4191.account_management_uri":"https://auth.example.org/account","org.matrix.msc4191.account_management_actions_supported":["session_end"]}`,
			"https://auth.example.org/account?action=session_end&device_id=PHONE"},
		{`{"account_management_uri":"https://auth.example.org/account"}`,
			"https://auth.example.org/account?action=org.matrix.session_end&device_id=PHONE"},
	} {
		deleted := false
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodDelete {
				deleted = true
			}
			_, _ = w.Write([]byte(tc.meta))
		}))
		c := testClient(t)
		c.cli.HomeserverURL, _ = url.Parse(srv.URL)
		config.AppCredentials.Account.RefreshToken = "refresh"
		var approve *NeedApprovalError
		err := c.SignOutDevice(context.Background(), "PHONE", "")
		config.AppCredentials.Account.RefreshToken = ""
		srv.Close()
		if !errors.As(err, &approve) || approve.URL != tc.want || deleted {
			t.Errorf("got %v (deleted %v), want %s", err, deleted, tc.want)
		}
	}
}

// Another page of the browser can reach the listener, but not the path.
func TestSSOWantsItsOwnPath(t *testing.T) {
	s := &SSOLogin{path: "/secret", token: make(chan string, 1)}
	for _, target := range []string{"/?loginToken=evil", "/secret"} {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
		if w.Code != http.StatusBadRequest || len(s.token) != 0 {
			t.Errorf("%s: %d, %d tokens", target, w.Code, len(s.token))
		}
	}
}

func TestOAuthWaitSurvivesNetworkErrors(t *testing.T) {
	old := oauthPoll
	oauthPoll = time.Millisecond
	defer func() { oauthPoll = old }()
	answers := []string{"", `{"error":"authorization_pending"}`, "", `{"access_token":"at","refresh_token":"rt","token_type":"Bearer","expires_in":300}`}
	polls := 0
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/auth_metadata"):
			_, _ = fmt.Fprintf(w, `{"issuer":"%[1]s/","authorization_endpoint":"%[1]s/a","token_endpoint":"%[1]s/token","device_authorization_endpoint":"%[1]s/d"}`, srv.URL)
		case strings.HasSuffix(r.URL.Path, "/whoami"):
			_, _ = w.Write([]byte(`{"user_id":"@alice:example.org"}`))
		case r.URL.Path == "/token":
			answer := answers[min(polls, len(answers)-1)]
			polls++
			if answer == "" { // The connection breaks
				conn, _, _ := w.(http.Hijacker).Hijack()
				_ = conn.Close()
				return
			}
			w.Header().Set("Content-Type", "application/json")
			if strings.Contains(answer, "error") {
				w.WriteHeader(http.StatusBadRequest)
			}
			_, _ = w.Write([]byte(answer))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cli, err := newMautrix(srv.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}
	o := &OAuthLogin{cli: cli, homeserver: srv.URL, clientID: "id", deviceID: "DEV", code: &oauth.DeviceCodeResponse{DeviceCode: "code"}}
	o.code.ExpiresIn.Duration = 20 * time.Second
	acc, err := o.Wait(context.Background())
	if err != nil || acc.AccessToken != "at" || acc.UserID != "@alice:example.org" {
		t.Errorf("%+v, %v after %d polls", acc, err, polls)
	}
}

// slidingServer answers the sync requests in order, then lets them wait.
func slidingServer(t *testing.T, answers ...string) (*Client, *atomic.Int32) {
	t.Helper()
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/sync") {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		i := int(n.Add(1)) - 1
		if i >= len(answers) {
			_, _ = io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
			return
		}
		if strings.Contains(answers[i], "errcode") {
			w.WriteHeader(http.StatusNotFound)
		}
		_, _ = w.Write([]byte(answers[i]))
	}))
	t.Cleanup(srv.Close)
	c, err := New(config.Account{Homeserver: srv.URL, UserID: "@a:b", AccessToken: "x"}, func(any) {})
	if err != nil {
		t.Fatal(err)
	}
	return c, &n
}

func TestSlidingHiccup(t *testing.T) {
	const unknown = `{"errcode":"M_UNRECOGNIZED"}`
	c, _ := slidingServer(t, unknown)
	if err := c.runSliding(context.Background()); !errors.Is(err, errSlidingUnsupported) {
		t.Errorf("never worked: %v", err)
	}

	c, n := slidingServer(t, `{"pos":"1"}`, unknown, `{"pos":"2"}`)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.runSliding(ctx) }()
	waitFor(t, func() bool { return n.Load() == 4 })
	cancel()
	if err := <-done; err != nil {
		t.Errorf("one 404 ended sliding sync: %v", err)
	}
}

// A server that forgets each connection must not get requests in a loop.
func TestUnknownPosWaits(t *testing.T) {
	const lost = `{"errcode":"M_UNKNOWN_POS"}`
	c, n := slidingServer(t, lost, lost, lost, lost, lost, lost, lost, lost)
	c.slide.pos = "saved"
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	if err := c.runSliding(ctx); err != nil {
		t.Fatal(err)
	}
	if got := n.Load(); got != 2 { // At once for the saved position, then a pause
		t.Errorf("%d requests in half a second", got)
	}
}
