package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/MattiaPun/MxTUI/internal/config"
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
	resp, err := http.Get("http://" + s.ln.Addr().String() + "/?loginToken=tok123")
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
