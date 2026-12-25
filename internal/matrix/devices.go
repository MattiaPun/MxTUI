package matrix

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"time"

	"github.com/MattiaPun/MxTUI/internal/config"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
	"maunium.net/go/mautrix/oauth"
)

// Device is one session of our account, for the device list popup.
type Device struct {
	ID       string
	Name     string
	LastIP   string
	LastSeen time.Time
	Current  bool
	Verified bool
}

// Devices lists our sessions, this one first, then by last activity.
func (c *Client) Devices(ctx context.Context) ([]Device, error) {
	resp, err := c.cli.GetDevicesInfo(ctx)
	if err != nil {
		return nil, err
	}
	mach := c.refs().mach
	var trusted map[id.DeviceID]bool
	if mach != nil {
		trusted = make(map[id.DeviceID]bool)
		keys, err := mach.FetchKeys(ctx, []id.UserID{c.cli.UserID}, true)
		if err != nil {
			log.Printf("[CRYPTO] Fetch own devices: %v", err)
		}
		for deviceID, dev := range keys[c.cli.UserID] {
			trust, _ := mach.ResolveTrustContext(ctx, dev)
			trusted[deviceID] = trust >= id.TrustStateCrossSignedVerified
		}
	}
	devices := make([]Device, 0, len(resp.Devices))
	for _, d := range resp.Devices {
		dev := Device{
			ID:       d.DeviceID.String(),
			Name:     d.DisplayName,
			LastIP:   d.LastSeenIP,
			Current:  d.DeviceID == c.cli.DeviceID,
			Verified: trusted[d.DeviceID],
		}
		if d.LastSeenTS > 0 {
			dev.LastSeen = time.UnixMilli(d.LastSeenTS)
		}
		if dev.Current && mach != nil {
			_, dev.Verified, _ = mach.GetOwnVerificationStatus(ctx)
		}
		devices = append(devices, dev)
	}
	sort.SliceStable(devices, func(i, j int) bool {
		if devices[i].Current != devices[j].Current {
			return devices[i].Current
		}
		return devices[i].LastSeen.After(devices[j].LastSeen)
	})
	return devices, nil
}

func (c *Client) RenameDevice(ctx context.Context, deviceID, name string) error {
	return c.cli.SetDeviceInfo(ctx, id.DeviceID(deviceID), &mautrix.ReqDeviceInfo{DisplayName: name})
}

// SignOutDevice deletes another session. The server asks for the account
// password first (user interactive auth): without one, ErrNeedPassword.
// OAuth accounts cannot use the API for it: they sign out on the account
// page of their server, given in a NeedApprovalError.
func (c *Client) SignOutDevice(ctx context.Context, deviceID, password string) error {
	if config.AppCredentials.Account.RefreshToken != "" {
		page, err := c.accountURL(ctx, deviceID)
		if err != nil {
			log.Printf("[CRYPTO] Account page: %v", err)
		} else if page != "" {
			return &NeedApprovalError{URL: page}
		}
	}
	// DeleteDevice drops the 401 body, which holds the UIA session
	req := mautrix.FullRequest{
		Method:      http.MethodDelete,
		URL:         c.cli.BuildClientURL("v3", "devices", deviceID),
		RequestJSON: &mautrix.ReqDeleteDevice[any]{},
	}
	body, err := c.cli.MakeFullRequest(ctx, req)
	if !isUIAError(err) {
		return err
	}
	if password == "" {
		return ErrNeedPassword
	}
	var uia mautrix.RespUserInteractive
	if json.Unmarshal(body, &uia) != nil {
		return err
	}
	if !uia.HasSingleStageFlow(mautrix.AuthTypePassword) {
		return fmt.Errorf("the server wants a sign-in method other than a password")
	}
	return c.cli.DeleteDevice(ctx, id.DeviceID(deviceID), &mautrix.ReqDeleteDevice[any]{Auth: c.uia(password, nil)(&uia)})
}

// accountURL links to the page that signs out a device on the account
// management page of the OAuth server (MSC4191), or "" when it has none.
func (c *Client) accountURL(ctx context.Context, deviceID string) (string, error) {
	meta, err := c.cli.OAuthGetServerMetadata(ctx)
	if err != nil {
		return "", err
	}
	page, actions := meta.AccountManagementURI, meta.AccountManagementActionsSupported
	if page == "" { // Unstable names
		page, _ = meta.Unrecognized["org.matrix.msc4191.account_management_uri"].(string)
		list, _ := meta.Unrecognized["org.matrix.msc4191.account_management_actions_supported"].([]any)
		for _, a := range list {
			if a, ok := a.(string); ok {
				actions = append(actions, oauth.AccountManagementAction(a))
			}
		}
	}
	if page == "" {
		return "", nil
	}
	// MSC4191's name, then older ones; MAS knows session_end if none is listed
	action := oauth.AccountManagementAction("org.matrix.session_end")
	for _, a := range []oauth.AccountManagementAction{oauth.AccountManagementActionDeviceDelete, "org.matrix.session_end", "session_end"} {
		if slices.Contains(actions, a) {
			action = a
			break
		}
	}
	u, err := url.Parse(page)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("action", string(action))
	q.Set("device_id", deviceID)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// identity is what we knew about a verified user before a device list
// change: their master key and devices.
type identity struct {
	master  id.Ed25519
	devices map[id.DeviceID]bool
}

// snapshotIdentities records the verified users among changed, before the
// Olm machine fetches their new keys.
func (c *Client) snapshotIdentities(ctx context.Context, changed []id.UserID) map[id.UserID]identity {
	if c.mach == nil || len(changed) == 0 {
		return nil
	}
	out := make(map[id.UserID]identity)
	for _, user := range changed {
		if user == c.cli.UserID {
			continue
		}
		if trusted, _ := c.mach.IsUserTrusted(ctx, user); !trusted {
			continue
		}
		keys, err := c.mach.GetCrossSigningPublicKeys(ctx, user)
		if err != nil || keys == nil {
			continue
		}
		devices, _ := c.mach.CryptoStore.GetDevices(ctx, user)
		known := make(map[id.DeviceID]bool, len(devices))
		for deviceID := range devices {
			known[deviceID] = true
		}
		out[user] = identity{master: keys.MasterKey, devices: known}
	}
	return out
}

// checkIdentities warns when a verified user changed their identity or
// added a device they did not sign.
// Shields refresh too: a sender may have signed their device meanwhile.
func (c *Client) checkIdentities(ctx context.Context, changed []id.UserID, before map[id.UserID]identity) {
	if c.mach == nil || len(changed) == 0 {
		return
	}
	for user, old := range before {
		keys, err := c.mach.CryptoStore.GetCrossSigningKeys(ctx, user)
		if err != nil {
			continue
		}
		if master, ok := keys[id.XSUsageMaster]; ok && master.Key != old.master {
			c.send(IdentityWarningMsg{UserID: user.String(), Text: user.String() + " changed their identity keys. Verify them again before trusting their messages."})
			continue
		}
		devices, _ := c.mach.CryptoStore.GetDevices(ctx, user)
		for deviceID, dev := range devices {
			if old.devices[deviceID] {
				continue
			}
			if trust, _ := c.mach.ResolveTrustContext(ctx, dev); trust < id.TrustStateCrossSignedVerified {
				c.send(IdentityWarningMsg{UserID: user.String(), Text: fmt.Sprintf("%s has a new session %s that they did not verify.", user, deviceID)})
			}
		}
	}
	if slices.Contains(changed, c.cli.UserID) {
		// A reset elsewhere drops our private keys and our verified state
		c.sendStatus(ctx)
	}
	c.refreshShields(ctx)
}
