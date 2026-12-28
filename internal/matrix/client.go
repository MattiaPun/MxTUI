package matrix

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/MattiaPun/MxTUI/internal/config"
	"github.com/MattiaPun/MxTUI/internal/mediacache"
	"github.com/rs/zerolog"
	"go.mau.fi/util/dbutil"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/crypto/backup"
	"maunium.net/go/mautrix/crypto/cryptohelper"
	"maunium.net/go/mautrix/crypto/verificationhelper"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
	"maunium.net/go/mautrix/oauth"
	"maunium.net/go/mautrix/pushrules"
)

const (
	clientName = "MxTUI"
	clientURI  = "https://github.com/MattiaPun/MxTUI"
)

// Client wraps mautrix and owns the in-memory room state fed by sync.
type Client struct {
	cli  *mautrix.Client
	send func(any)

	mu          sync.Mutex
	saveMu      sync.Mutex // Serializes state file writes
	encMu       sync.Mutex // Serializes encryption of messages
	rooms       map[id.RoomID]*roomData
	direct      map[id.RoomID]bool
	ignored     map[id.UserID]bool // See ignore.go
	mode        string
	notifyLevel map[id.RoomID]string // From m.push_rules, only rooms that differ from the default
	lastErr     string
	changed     map[string]bool
	gaps        map[string]bool // See UpdateMsg.Gaps
	notify      chan struct{}
	slide       slidingState
	nextBatch   string // /sync v2 token, saved with the room state
	dirty       bool   // Room state changed since the last save
	cryptoErr   string // Shown while encryption could not start

	media    *mediacache.Cache // nil: no disk cache
	synced   bool              // The first sync of this run is in: what follows is news
	notices  []Notice          // For the next UpdateMsg
	rules    *pushrules.PushRuleset
	rawRules json.RawMessage      // m.push_rules as received, saved with the state
	presence map[id.UserID]string // Of the partners in direct chats
	own      string               // Own presence, see SetPresence

	pickleKey string
	crypto    *cryptohelper.CryptoHelper // nil until sync starts, or when it failed
	db        *dbutil.Database           // crypto.db, open from Start to Stop; also the state store
	stopSync  context.CancelFunc
	syncDone  chan struct{}

	// E2EE, set once by startCrypto. See crypto.go, verification.go, security.go.
	mach         *crypto.OlmMachine
	verify       *verificationhelper.VerificationHelper
	vsyncer      *mautrix.DefaultSyncer   // Private syncer that feeds verify
	vstore       *lockedStore             // verify's transactions
	verifyEvents []*event.Event           // Verification events of the last sync batch, under mu
	keyRequested map[id.SessionID]bool    // Room keys asked for this run, under mu
	memberSeen   map[[2]string]id.EventID // Last m.room.member per room and user, see markResent; sync goroutine only
	devFetched   map[string]bool          // Sender devices looked up this run (user|sender key), under mu
	security     SecurityMsg              // Last state sent to the UI, under mu
	recoveryKey  string                   // New recovery key not shown yet, under mu
	backupKey    *backup.MegolmBackupKey  // Goes with backupVer, both under mu
	backupVer    id.KeyBackupVersion
	backupWake   chan struct{}
	v2Identities map[id.UserID]identity // Verified users before a /sync v2 batch, sync goroutine only

	vmu          sync.Mutex // Serializes events into the verification helper
	heldVerify   map[id.VerificationTransactionID][]*event.Event
	confirmedSAS map[id.VerificationTransactionID]bool
}

func newMautrix(homeserver string, userID id.UserID, token string) (*mautrix.Client, error) {
	cli, err := mautrix.NewClient(homeserver, userID, token)
	if err != nil {
		return nil, err
	}
	cli.UserAgent = clientName + "/" + mautrix.DefaultUserAgent
	// Trace level logs request bodies, including OAuth token exchanges
	level := zerolog.DebugLevel
	if !config.AppCredentials.Security.RedactCredentialsInLogs {
		level = zerolog.TraceLevel
	}
	cli.Log = zerolog.New(log.Writer()).Level(level).With().Timestamp().Logger()
	return cli, nil
}

// New builds a client from saved credentials. send delivers UI messages
// (p.Send in main); it is called from the sync goroutine.
func New(acc config.Account, send func(any)) (*Client, error) {
	cli, err := newMautrix(acc.Homeserver, id.UserID(acc.UserID), acc.AccessToken)
	if err != nil {
		return nil, err
	}
	cli.DeviceID = id.DeviceID(acc.DeviceID)

	if acc.RefreshToken != "" {
		cli.OAuthSetTokens(acc.OAuthClientID, acc.RefreshToken, acc.AccessToken, time.Unix(acc.TokenExpiry, 0))
		cli.SaveNewToken = func(_ context.Context, refreshToken, accessToken string, expiry time.Time) error {
			return config.SaveTokens(acc.DeviceID, refreshToken, accessToken, expiry)
		}
	}

	cache, err := mediaCache()
	if err != nil {
		log.Printf("[MEDIA] No cache: %v", err)
	}
	return &Client{
		media:     cache,
		own:       config.AppConfig.App.Presence,
		cli:       cli,
		send:      send,
		pickleKey: acc.PickleKey,
		rooms:     make(map[id.RoomID]*roomData),
		direct:    make(map[id.RoomID]bool),
		changed:   make(map[string]bool),
		gaps:      make(map[string]bool),
		notify:    make(chan struct{}, 1),
		mode:      ModeConnecting,
	}, nil
}

func (c *Client) UserID() string { return c.cli.UserID.String() }

var wellKnownClient = &http.Client{Timeout: 30 * time.Second} // Swapped in tests

// ResolveHomeserver returns the client API base URL. An explicit homeserver
// wins; otherwise the server name of a full user ID goes through .well-known.
func ResolveHomeserver(ctx context.Context, homeserver, user string) (string, error) {
	if homeserver != "" {
		if !strings.Contains(homeserver, "://") {
			homeserver = "https://" + homeserver
		}
		return strings.TrimSuffix(homeserver, "/"), nil
	}

	_, server, err := id.UserID(user).Parse()
	if err != nil || server == "" {
		return "", fmt.Errorf("enter a homeserver or a full user ID (@user:server)")
	}

	wk, err := mautrix.DiscoverClientAPIWithClient(ctx, wellKnownClient, server)
	if err != nil {
		return "", fmt.Errorf("well-known lookup failed: %w", err)
	}
	if wk == nil || wk.Homeserver.BaseURL == "" {
		return "https://" + server, nil
	}
	return strings.TrimSuffix(wk.Homeserver.BaseURL, "/"), nil
}

func randomKey() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawStdEncoding.EncodeToString(b)
}

// LoginPassword logs in with m.login.password. The password is never stored.
func LoginPassword(ctx context.Context, homeserver, user, password string) (config.Account, error) {
	hs, err := ResolveHomeserver(ctx, homeserver, user)
	if err != nil {
		return config.Account{}, err
	}

	cli, err := newMautrix(hs, "", "")
	if err != nil {
		return config.Account{}, err
	}

	resp, err := cli.Login(ctx, &mautrix.ReqLogin{
		Type:                     mautrix.AuthTypePassword,
		Identifier:               mautrix.UserIdentifier{Type: mautrix.IdentifierTypeUser, User: user},
		Password:                 password,
		InitialDeviceDisplayName: clientName,
	})
	if err != nil {
		return config.Account{}, err
	}

	return accountFromLogin(hs, resp), nil
}

func accountFromLogin(hs string, resp *mautrix.RespLogin) config.Account {
	if resp.WellKnown != nil && resp.WellKnown.Homeserver.BaseURL != "" {
		hs = strings.TrimSuffix(resp.WellKnown.Homeserver.BaseURL, "/")
	}
	return config.Account{
		Homeserver:  hs,
		UserID:      resp.UserID.String(),
		DeviceID:    resp.DeviceID.String(),
		AccessToken: resp.AccessToken,
		PickleKey:   randomKey(),
	}
}

// SSOLogin is a running m.login.sso flow. The homeserver redirects the
// browser to a loopback listener with a login token.
type SSOLogin struct {
	cli        *mautrix.Client
	homeserver string
	url        string
	path       string // Secret, so no other page can hand us its own token
	ln         net.Listener
	token      chan string
}

// StartSSO checks that the server offers SSO and starts the loopback listener.
func StartSSO(ctx context.Context, homeserver, user string) (*SSOLogin, error) {
	hs, err := ResolveHomeserver(ctx, homeserver, user)
	if err != nil {
		return nil, err
	}
	cli, err := newMautrix(hs, "", "")
	if err != nil {
		return nil, err
	}
	flows, err := cli.GetLoginFlows(ctx)
	if err != nil {
		return nil, err
	}
	if !flows.HasFlow(mautrix.AuthTypeSSO) {
		return nil, fmt.Errorf("server does not offer SSO login")
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &SSOLogin{cli: cli, homeserver: hs, ln: ln, path: "/" + rand.Text(), token: make(chan string, 1)}
	s.url = cli.BuildURLWithQuery(mautrix.ClientURLPath{"v3", "login", "sso", "redirect"},
		map[string]string{"redirectUrl": "http://" + ln.Addr().String() + s.path})
	go func() { _ = http.Serve(ln, s) }()
	return s, nil
}

func (s *SSOLogin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("loginToken")
	if token == "" || r.URL.Path != s.path {
		http.Error(w, "not a login of MxTUI", http.StatusBadRequest)
		return
	}
	select {
	case s.token <- token:
	default:
	}
	_, _ = fmt.Fprintln(w, "MxTUI is logged in. You can close this tab.")
}

func (s *SSOLogin) URL() string  { return s.url }
func (s *SSOLogin) Code() string { return "" }

// Wait blocks until the browser comes back with a token, then logs in with it.
func (s *SSOLogin) Wait(ctx context.Context) (config.Account, error) {
	defer func() { _ = s.ln.Close() }()
	var token string
	select {
	case <-ctx.Done():
		return config.Account{}, ctx.Err()
	case token = <-s.token:
	}
	resp, err := s.cli.Login(ctx, &mautrix.ReqLogin{
		Type:                     mautrix.AuthTypeToken,
		Token:                    token,
		InitialDeviceDisplayName: clientName,
	})
	if err != nil {
		return config.Account{}, err
	}
	return accountFromLogin(s.homeserver, resp), nil
}

// OAuthLogin is a running OAuth 2.0 device authorization grant (MAS).
type OAuthLogin struct {
	cli        *mautrix.Client
	homeserver string
	clientID   string
	deviceID   id.DeviceID
	code       *oauth.DeviceCodeResponse
}

// StartOAuth registers MxTUI as a public native client and asks for a device
// code. The user opens URL() in any browser, on any device, and enters Code().
func StartOAuth(ctx context.Context, homeserver, user string) (*OAuthLogin, error) {
	hs, err := ResolveHomeserver(ctx, homeserver, user)
	if err != nil {
		return nil, err
	}

	cli, err := newMautrix(hs, "", "")
	if err != nil {
		return nil, err
	}

	meta, err := cli.OAuthGetServerMetadata(ctx)
	if err != nil {
		return nil, fmt.Errorf("server does not support OAuth login: %w", err)
	}
	if meta.DeviceAuthorizationEndpoint == "" {
		return nil, fmt.Errorf("server does not support the OAuth device code flow")
	}

	reg, err := cli.OAuthRegisterClient(ctx, &oauth.ClientMetadata{
		ApplicationType: oauth.ApplicationTypeNative,
		ClientName:      clientName,
		ClientURI:       clientURI,
		// Only the device code grant is used. Some servers (Tuwunel) refuse
		// clients without authorization_code and a redirect URI, so declare a
		// loopback one (RFC 8252) as well.
		GrantTypes:              []oauth.GrantType{oauth.GrantTypeAuthorizationCode, oauth.GrantTypeDeviceCode, oauth.GrantTypeRefreshToken},
		ResponseTypes:           []oauth.ResponseType{oauth.ResponseTypeCode},
		RedirectURIs:            []string{"http://127.0.0.1/callback"},
		TokenEndpointAuthMethod: oauth.AuthMethodNone,
	})
	if err != nil {
		return nil, fmt.Errorf("client registration failed: %w", err)
	}

	// Matrix device IDs are client-chosen under OAuth
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	deviceID := id.DeviceID(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw))

	var hint id.UserID
	if strings.HasPrefix(user, "@") {
		hint = id.UserID(user)
	}

	code, err := cli.OAuthGenerateDeviceCode(ctx, oauth.GenerateDeviceCodeParams{
		Scopes:     oauth.ScopeList{oauth.ScopeOpenID, oauth.ScopeClientAPI, oauth.ScopeDevice(deviceID)},
		UserIDHint: hint,
	})
	if err != nil {
		return nil, err
	}

	return &OAuthLogin{cli: cli, homeserver: hs, clientID: reg.ClientID, deviceID: deviceID, code: code}, nil
}

func (o *OAuthLogin) URL() string {
	if o.code.VerificationURIComplete != "" {
		return o.code.VerificationURIComplete
	}
	return o.code.VerificationURI
}

func (o *OAuthLogin) Code() string { return o.code.UserCode }

var oauthPoll = 5 * time.Second // Shorter in tests

// Wait polls the token endpoint until the user approves, denies or the code expires.
func (o *OAuthLogin) Wait(ctx context.Context) (config.Account, error) {
	interval := max(o.code.Interval.Duration, oauthPoll)
	deadline := time.Now().Add(o.code.ExpiresIn.Duration)

	var failed error
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return config.Account{}, ctx.Err()
		case <-time.After(interval):
		}

		start := time.Now()
		tok, err := o.cli.OAuthPollDeviceCode(ctx, oauth.PollDeviceCodeParams{DeviceCode: o.code.DeviceCode, ClientID: o.clientID})
		if err != nil {
			switch errCode(err) {
			case "authorization_pending":
				failed = nil
				continue
			case "slow_down":
				interval += oauthPoll
				continue
			case "": // No answer from the server itself: the user may be approving
				log.Printf("[AUTH] Poll failed: %v", err)
				failed = err
				continue
			}
			return config.Account{}, err
		}

		o.cli.AccessToken = tok.AccessToken
		who, err := o.cli.Whoami(ctx)
		if err != nil {
			return config.Account{}, err
		}

		return config.Account{
			Homeserver:    o.homeserver,
			UserID:        who.UserID.String(),
			DeviceID:      o.deviceID.String(),
			AccessToken:   tok.AccessToken,
			RefreshToken:  tok.RefreshToken,
			OAuthClientID: o.clientID,
			TokenExpiry:   start.Add(tok.ExpiresIn.Duration).Unix(),
			PickleKey:     randomKey(),
		}, nil
	}

	if failed != nil {
		return config.Account{}, fmt.Errorf("login code expired: %w", failed)
	}
	return config.Account{}, fmt.Errorf("login code expired, try again")
}

// Logout invalidates the session on the server. Local state is wiped by the caller.
func (c *Client) Logout(ctx context.Context) error {
	c.Stop()
	if config.CurrentAccount().RefreshToken != "" {
		return c.cli.OAuthRevokeToken(ctx)
	}
	_, err := c.cli.Logout(ctx)
	return err
}
