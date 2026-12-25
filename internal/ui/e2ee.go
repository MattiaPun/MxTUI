package ui

import (
	"context"
	"errors"
	"log"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/MattiaPun/MxTUI/internal/config"
	"github.com/MattiaPun/MxTUI/internal/matrix"
	"github.com/atotto/clipboard"
)

// E2EE popups: the security menu (ctrl+v), recovery key entry and display,
// password prompts, the device list, user verification and key warnings.
// The verification popup itself (verifyState) wins over all of them, so an
// incoming request shows from any screen.

const (
	popupNone      = iota
	popupSecurity  // Status and actions; opens by itself for an unverified session
	popupRecovery  // Enter the recovery key or passphrase
	popupKey       // Show a new recovery key once
	popupPassword  // Account password for cross-signing setup, reset or sign-out
	popupDevices   // Our sessions
	popupRename    // New name for a device
	popupVerifyWho // User ID to verify
	popupWarnings  // A verified user's keys changed
	popupReset     // Confirm a new recovery key
	popupApprove   // An OAuth account approves a reset or sign-out in the browser
)

// What a password prompt is for.
const (
	pwSetup = iota
	pwReset
	pwSignOut
)

type e2eeState struct {
	status    matrix.SecurityMsg
	roomTrust map[string]matrix.RoomTrust

	popup    int
	input    textinput.Model
	err      string // Shown in the popup
	busy     bool
	pwFor    int
	target   string // Device of a rename or sign-out
	asked    bool   // The unverified-session popup opened once already
	deferred bool   // Opened by itself while the user typed: waits until the composer is left
	key      string // Recovery key on show
	url      string // Page to approve on
	copied   string // Copy result
	devices  []matrix.Device
	devIdx   int
	warnings []string

	verify  *verifyState
	pending []matrix.VerifyMsg // Requests that came in while another verification ran
}

type verifyState struct {
	matrix.VerifyMsg
	user      string // Other side; empty while unknown
	device    string
	showQR    bool
	confirmed bool // We pressed "match" and wait for the other side
}

// e2eeResultMsg ends a background security action.
type e2eeResultMsg struct {
	action  string
	err     error
	devices []matrix.Device
	txnID   string
	user    string
}

type roomTrustMsg struct {
	roomID string
	trust  matrix.RoomTrust
}

func (s *e2eeState) open(popup int, prompt, value string, hidden bool) tea.Cmd {
	s.popup, s.err, s.busy, s.deferred = popup, "", false, false
	if prompt == "" {
		return nil
	}
	s.input = textinput.New()
	s.input.Prompt = prompt
	s.input.SetValue(value)
	if hidden {
		s.input.EchoMode = textinput.EchoPassword
	}
	s.input.Focus()
	return textinput.Blink
}

// active reports whether a popup is open.
func (s *e2eeState) active() bool { return s.verify != nil || s.popup != popupNone }

// e2eeShown reports whether a popup shows and takes the keys. One that
// opened by itself waits while the composer has the focus, so it cannot
// eat what the user types.
func (m model) e2eeShown() bool {
	return m.e2ee.active() && (!m.e2ee.deferred || m.focus != focusComposer)
}

// deferPopup holds back a popup that just opened by itself if the user is
// typing, with a notice in the header instead.
func (m *model) deferPopup(notice string) {
	if m.focus == focusComposer {
		m.e2ee.deferred = true
		m.status = notice + ": press esc to see it"
	}
}

func e2eeCmd(action string, f func(ctx context.Context) error) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 2*requestTimeout)
		defer cancel()
		return e2eeResultMsg{action: action, err: f(ctx)}
	}
}

func roomTrustCmd(client *matrix.Client, roomID string) tea.Cmd {
	if client == nil || roomID == "" {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		trust, err := client.RoomTrust(ctx, roomID)
		if err != nil {
			log.Printf("[CRYPTO] Room trust %s: %v", roomID, err)
		}
		return roomTrustMsg{roomID: roomID, trust: trust}
	}
}

func devicesCmd(client *matrix.Client) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		devices, err := client.Devices(ctx)
		return e2eeResultMsg{action: "devices", devices: devices, err: err}
	}
}

// startVerifyCmd asks a user, or with device set only that device of ours.
func startVerifyCmd(client *matrix.Client, user, roomID, device string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		var txn string
		var err error
		if device != "" {
			txn, err = client.VerifyDevice(ctx, device)
		} else {
			txn, err = client.StartVerification(ctx, user, roomID)
		}
		return e2eeResultMsg{action: "start", txnID: txn, user: user, err: err}
	}
}

// handleE2EEMsg handles the messages of this file. ok is false for others.
func (m model) handleE2EEMsg(msg tea.Msg) (model, tea.Cmd, bool) {
	s := &m.e2ee
	switch msg := msg.(type) {
	case matrix.SecurityMsg:
		s.status = msg
		var cmd tea.Cmd
		switch {
		case msg.RecoveryKey != "":
			s.key, s.copied = msg.RecoveryKey, ""
			s.open(popupKey, "", "", false)
			m.deferPopup("new recovery key")
		case msg.NeedPassword && !s.asked:
			s.asked = true
			s.pwFor = pwSetup
			cmd = s.open(popupPassword, "Password: ", "", true)
			m.deferPopup("encryption setup needs your password")
		case msg.CrossSigning && !msg.Verified && !s.asked && s.popup == popupNone:
			s.asked = true
			s.open(popupSecurity, "", "", false)
			m.deferPopup("verify this session")
		}
		return m, tea.Batch(cmd, roomTrustCmd(m.client, m.openRoom)), true

	case matrix.VerifyMsg:
		return m, m.handleVerify(msg), true

	case matrix.IdentityWarningMsg:
		s.warnings = append(s.warnings, msg.Text)
		if s.popup == popupNone {
			s.open(popupWarnings, "", "", false)
			m.deferPopup("encryption warning")
		}
		return m, roomTrustCmd(m.client, m.openRoom), true

	case roomTrustMsg:
		if s.roomTrust == nil {
			s.roomTrust = make(map[string]matrix.RoomTrust)
		}
		s.roomTrust[msg.roomID] = msg.trust
		return m, nil, true

	case e2eeResultMsg:
		return m, m.handleE2EEResult(msg), true
	}
	return m, nil, false
}

func (m *model) handleE2EEResult(msg e2eeResultMsg) tea.Cmd {
	s := &m.e2ee
	s.busy = false
	if errors.Is(msg.err, matrix.ErrNeedPassword) {
		// pwFor still says what the prompt was for: setup, reset or sign-out
		cmd := s.open(popupPassword, "Password: ", "", true)
		s.err = msg.err.Error()
		return cmd
	}
	var approve *matrix.NeedApprovalError
	if errors.As(msg.err, &approve) {
		if s.popup == popupApprove {
			s.err = "Not approved yet. Approve it in the browser, then press enter."
			return nil
		}
		s.open(popupApprove, "", "", false)
		s.url, s.copied = approve.URL, ""
		return openBrowser(approve.URL)
	}
	if msg.err != nil {
		log.Printf("[CRYPTO] %s: %v", msg.action, msg.err)
		if s.verify != nil && msg.action != "devices" {
			s.verify.Step, s.verify.Reason = matrix.VerifyCancelled, msg.err.Error()
			return nil
		}
		if s.popup == popupNone {
			m.status = msg.action + ": " + msg.err.Error()
		}
		s.err = msg.err.Error()
		return nil
	}

	switch msg.action {
	case "start":
		switch {
		case s.verify == nil:
			s.verify = &verifyState{VerifyMsg: matrix.VerifyMsg{TxnID: msg.txnID, Step: matrix.VerifyWaiting}, user: msg.user}
		case s.verify.TxnID == "":
			s.verify.TxnID = msg.txnID // Keeps the device we asked
		}
	case "devices":
		s.devices = msg.devices
		s.devIdx = clamp(s.devIdx, 0, len(s.devices)-1)
	case "unlock", "setup":
		if s.popup != popupKey { // The new recovery key may arrive first
			s.open(popupNone, "", "", false)
		}
		return roomTrustCmd(m.client, m.openRoom)
	case "rename", "signout":
		s.open(popupDevices, "", "", false)
		return devicesCmd(m.client)
	}
	return nil
}

// handleVerify moves the verification popup to the step the helper reports.
func (m *model) handleVerify(msg matrix.VerifyMsg) tea.Cmd {
	s := &m.e2ee
	if msg.Step == matrix.VerifyRequested {
		notify := notifyCmd("Verification request", msg.UserID+" wants to verify a session with you.")
		if msg.Self(m.client.UserID()) {
			notify = notifyCmd("Verification request", "Your session "+msg.DeviceID+" wants to verify this one.")
		}
		if s.verify != nil && s.verify.Step < matrix.VerifyDone && s.verify.TxnID != msg.TxnID {
			s.pending = append(s.pending, msg)
			return notify
		}
		s.verify = &verifyState{VerifyMsg: msg, user: msg.UserID, device: msg.DeviceID}
		m.deferPopup("verification request from " + msg.UserID)
		return notify
	}
	if s.verify == nil || (s.verify.TxnID != "" && s.verify.TxnID != msg.TxnID) {
		// A late step of a dismissed verification, or a pending request cancelled
		for i, p := range s.pending {
			if p.TxnID == msg.TxnID && msg.Step == matrix.VerifyCancelled {
				s.pending = append(s.pending[:i], s.pending[i+1:]...)
				break
			}
		}
		return nil
	}
	v := s.verify
	user, device, qr := v.user, v.device, v.QR
	v.VerifyMsg = msg
	v.user = user
	if msg.DeviceID != "" {
		device = msg.DeviceID
	}
	v.device = device
	if msg.Step != matrix.VerifyReady && msg.QR == nil {
		v.QR = qr // Keep the code while it may still be scanned
	}
	v.confirmed = false
	if msg.Step == matrix.VerifyDone {
		return roomTrustCmd(m.client, m.openRoom)
	}
	return nil
}

// closeVerify dismisses the verification popup and shows the next request.
func (s *e2eeState) closeVerify() {
	s.verify = nil
	if len(s.pending) > 0 {
		next := s.pending[0]
		s.pending = s.pending[1:]
		s.verify = &verifyState{VerifyMsg: next, user: next.UserID, device: next.DeviceID}
	}
}

// e2eeKeys handles keys while a popup is open.
func (m model) e2eeKeys(msg tea.Msg) (tea.Model, tea.Cmd) {
	s := &m.e2ee
	if s.verify != nil {
		return m, m.verifyKeys(keyOf(msg))
	}
	key := keyOf(msg)
	kb := config.AppConfig.Keybinds
	back := keyMatches(key, kb.Global.Back)
	if s.busy {
		return m, nil
	}

	switch s.popup {
	case popupSecurity:
		return m, m.securityKeys(key, back)

	case popupKey:
		switch {
		case key == "c":
			var cmd tea.Cmd
			s.copied, cmd = copyText(s.key)
			return m, cmd
		case key == "enter" || back:
			s.key = ""
			s.open(popupNone, "", "", false)
		}
		return m, nil

	case popupReset:
		switch {
		case key == "y":
			s.pwFor = pwReset
			if oauthAccount() { // Asks for a password only if the server does
				s.busy = true
				return m, e2eeCmd("setup", func(ctx context.Context) error { return m.client.ResetRecovery(ctx, "") })
			}
			return m, s.open(popupPassword, "Password: ", "", true)
		case key == "n" || back:
			s.open(popupSecurity, "", "", false)
		}
		return m, nil

	case popupWarnings:
		if key == "enter" || back {
			s.warnings = s.warnings[min(1, len(s.warnings)):]
			if len(s.warnings) == 0 {
				s.open(popupNone, "", "", false)
			}
		}
		return m, nil

	case popupDevices:
		return m, m.deviceKeys(key, back)

	case popupApprove:
		switch {
		case key == "c":
			var cmd tea.Cmd
			s.copied, cmd = copyText(s.url)
			return m, cmd
		case key == "o":
			return m, openBrowser(s.url)
		case key == "enter" && s.pwFor == pwReset:
			s.busy, s.err = true, ""
			return m, e2eeCmd("setup", func(ctx context.Context) error { return m.client.ResetRecovery(ctx, "") })
		case key == "enter" || (back && s.pwFor == pwSignOut):
			s.open(popupDevices, "", "", false)
			return m, devicesCmd(m.client)
		case back:
			s.open(popupNone, "", "", false)
		}
		return m, nil

	case popupRecovery, popupPassword, popupRename, popupVerifyWho:
		if back {
			next := popupNone
			if s.popup == popupRename {
				next = popupDevices
			}
			s.open(next, "", "", false)
			return m, nil
		}
		if key == "enter" {
			return m, m.submitInput(strings.TrimSpace(s.input.Value()))
		}
		var cmd tea.Cmd
		s.input, cmd = s.input.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m *model) securityKeys(key string, back bool) tea.Cmd {
	s := &m.e2ee
	client := m.client
	switch {
	case back:
		s.open(popupNone, "", "", false)
	case key == "v":
		s.open(popupNone, "", "", false)
		s.verify = &verifyState{VerifyMsg: matrix.VerifyMsg{Step: matrix.VerifyWaiting}, user: client.UserID()}
		return startVerifyCmd(client, "", "", "")
	case key == "r":
		return s.open(popupRecovery, "Key: ", "", false)
	case key == "u":
		return s.open(popupVerifyWho, "User: ", client.DMPartner(m.openRoom), false)
	case key == "d":
		s.open(popupDevices, "", "", false)
		return devicesCmd(client)
	case key == "n":
		s.open(popupReset, "", "", false)
	}
	return nil
}

func (m *model) deviceKeys(key string, back bool) tea.Cmd {
	s := &m.e2ee
	nav := config.AppConfig.Keybinds.Navigation
	switch {
	case back:
		s.open(popupNone, "", "", false)
	case keyMatches(key, nav.Up):
		s.devIdx = max(s.devIdx-1, 0)
	case keyMatches(key, nav.Down):
		s.devIdx = min(s.devIdx+1, len(s.devices)-1)
	}
	if s.devIdx >= len(s.devices) {
		return nil
	}
	dev := s.devices[s.devIdx]
	switch key {
	case "r":
		s.target = dev.ID
		return s.open(popupRename, "Name: ", dev.Name, false)
	case "v":
		if dev.Current {
			s.err = "This is the current session: pick another one"
			return nil
		}
		s.open(popupNone, "", "", false)
		s.verify = &verifyState{VerifyMsg: matrix.VerifyMsg{Step: matrix.VerifyWaiting}, user: m.client.UserID(), device: dev.ID}
		return startVerifyCmd(m.client, "", "", dev.ID)
	case "x":
		if dev.Current {
			s.err = "Use the log out key to sign out this session"
			return nil
		}
		s.target, s.pwFor = dev.ID, pwSignOut
		if oauthAccount() { // On the server's account page, or with a password
			s.busy = true
			target := dev.ID
			return e2eeCmd("signout", func(ctx context.Context) error { return m.client.SignOutDevice(ctx, target, "") })
		}
		return s.open(popupPassword, "Password: ", "", true)
	}
	return nil
}

// submitInput runs the action of a text prompt.
func (m *model) submitInput(value string) tea.Cmd {
	s := &m.e2ee
	client := m.client
	switch s.popup {
	case popupRecovery:
		if value == "" {
			return nil
		}
		s.busy, s.err = true, ""
		return e2eeCmd("unlock", func(ctx context.Context) error { return client.Unlock(ctx, value) })
	case popupPassword:
		s.busy, s.err = true, ""
		password := s.input.Value() // Spaces may be part of a password
		switch s.pwFor {
		case pwSignOut:
			target := s.target
			return e2eeCmd("signout", func(ctx context.Context) error { return client.SignOutDevice(ctx, target, password) })
		case pwReset:
			return e2eeCmd("setup", func(ctx context.Context) error { return client.ResetRecovery(ctx, password) })
		}
		return e2eeCmd("setup", func(ctx context.Context) error { return client.SetupCrossSigning(ctx, password) })
	case popupRename:
		s.busy, s.err = true, ""
		target := s.target
		return e2eeCmd("rename", func(ctx context.Context) error { return client.RenameDevice(ctx, target, value) })
	case popupVerifyWho:
		if !strings.HasPrefix(value, "@") || !strings.Contains(value, ":") {
			s.err = "Enter a full user ID, like @alice:example.org"
			return nil
		}
		return m.verifyUser(value, m.openRoom)
	}
	return nil
}

// verifyUser asks another user to verify, in roomID if it is a chat with them.
func (m *model) verifyUser(user, roomID string) tea.Cmd {
	if m.client.DMPartner(roomID) != user {
		roomID = ""
	}
	m.e2ee.open(popupNone, "", "", false)
	m.e2ee.verify = &verifyState{VerifyMsg: matrix.VerifyMsg{Step: matrix.VerifyWaiting}, user: user}
	return startVerifyCmd(m.client, user, roomID, "")
}

// verifyKeys drives the verification popup.
func (m *model) verifyKeys(key string) tea.Cmd {
	s := &m.e2ee
	v := s.verify
	client := m.client
	txn := v.TxnID
	back := keyMatches(key, config.AppConfig.Keybinds.Global.Back)

	if v.Step >= matrix.VerifyDone {
		if key == "enter" || back {
			s.closeVerify()
		}
		return nil
	}
	if back || (key == "n" && v.Step == matrix.VerifyRequested) {
		s.closeVerify()
		if txn == "" {
			return nil // The request is not out yet; the helper times it out
		}
		return e2eeCmd("cancel", func(ctx context.Context) error { return client.CancelVerification(ctx, txn, false) })
	}

	switch v.Step {
	case matrix.VerifyRequested:
		if key == "y" || key == "enter" {
			return e2eeCmd("accept", func(ctx context.Context) error { return client.AcceptVerification(ctx, txn) })
		}
	case matrix.VerifyReady:
		switch {
		case key == "s" && v.SAS:
			return e2eeCmd("sas", func(ctx context.Context) error { return client.StartSAS(ctx, txn) })
		case key == "c" && v.QR != nil:
			v.showQR = !v.showQR
		}
	case matrix.VerifySAS:
		switch {
		case key == "y" && !v.confirmed:
			v.confirmed = true
			return e2eeCmd("confirm", func(ctx context.Context) error { return client.ConfirmSAS(ctx, txn) })
		case key == "n":
			v.Step, v.Reason = matrix.VerifyCancelled, "You said the emoji did not match. Nobody was verified."
			return e2eeCmd("mismatch", func(ctx context.Context) error { return client.CancelVerification(ctx, txn, true) })
		}
	case matrix.VerifyScanned:
		switch key {
		case "y":
			return e2eeCmd("confirm", func(ctx context.Context) error { return client.ConfirmQRScanned(ctx, txn) })
		case "n":
			v.Step, v.Reason = matrix.VerifyCancelled, "The other device did not confirm. Nobody was verified."
			return e2eeCmd("mismatch", func(ctx context.Context) error { return client.CancelVerification(ctx, txn, true) })
		}
	}
	return nil
}

// oauthAccount reports a login through OAuth (MAS): the server may want an
// approval in the browser instead of the password.
func oauthAccount() bool { return config.AppCredentials.Account.RefreshToken != "" }

// copyText copies to the system clipboard, or through the terminal (OSC 52)
// when there is none, for example over SSH.
func copyText(s string) (string, tea.Cmd) {
	if err := clipboard.WriteAll(s); err == nil {
		return "Copied to the clipboard.", nil
	}
	return "Sent to the terminal clipboard (OSC 52).", tea.SetClipboard(s)
}
