package ui

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"git.punjwani.pm/Mattia/MxTUI/internal/config"
	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
	"github.com/atotto/clipboard"
)

// E2EE popups: the security menu (ctrl+v), recovery key entry and display,
// password prompts, the device list, user verification and key warnings.
// The verification popup itself (verifyState) wins over all of them. None
// opens by itself, or a key meant for something else could answer it: the
// header says what waits, and ctrl+v opens it. See waiting.

const (
	popupNone      = iota
	popupSecurity  // Status and actions
	popupRecovery  // Enter the recovery key or passphrase
	popupKey       // Show a new recovery key once
	popupPassword  // Account password for cross-signing setup, reset or sign-out
	popupDevices   // Our sessions
	popupRename    // New name for a device
	popupVerifyWho // User ID to verify
	popupWarnings  // A verified user's keys changed
	popupReset     // Confirm a new recovery key
	popupApprove   // An OAuth account approves a reset or sign-out in the browser
	popupKeyFile   // Room key file to write or read
	popupKeyPass   // Its passphrase
	popupKeyAgain  // The passphrase of a new file once more
)

// A room key file can hold very many keys.
const keyFileTimeout = 10 * time.Minute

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
	asked    bool   // ask was set already, once is enough
	ask      int    // Popup to propose: verify this session, or finish the setup
	key      string // Recovery key to show
	url      string // Page to approve on
	copied   string // Copy result
	export   bool   // Write the room key file, not read it
	path     string // The room key file
	pass     string // First entry of its passphrase; open forgets it
	devices  []matrix.Device
	devIdx   int
	warnings []string

	verify  *verifyState
	pending []matrix.VerifyMsg // Requests that came in while another verification ran
	ended   map[string]bool    // Transactions we are done with: late news of them does not count
}

type verifyState struct {
	matrix.VerifyMsg
	user      string // Other side; empty while unknown
	device    string
	showQR    bool
	confirmed bool // We pressed "match" and wait for the other side
	waits     bool // An incoming request that the user did not open yet
	busy      bool // An answer is on its way
}

// e2eeResultMsg ends a background security action.
type e2eeResultMsg struct {
	action  string
	err     error
	status  string // Good news for the status line
	devices []matrix.Device
	verify  *verifyState // The verification it belongs to
	txnID   string
}

type roomTrustMsg struct {
	roomID string
	trust  matrix.RoomTrust
}

func (s *e2eeState) open(popup int, prompt, value string, hidden bool) tea.Cmd {
	s.popup, s.err, s.busy, s.pass = popup, "", false, ""
	if prompt == "" {
		return nil
	}
	s.input = newInput(prompt)
	s.input.SetValue(value)
	if hidden {
		s.input.EchoMode = textinput.EchoPassword
	}
	s.input.Focus()
	return textinput.Blink
}

// verifying reports whether the verification popup is open.
func (s *e2eeState) verifying() bool { return s.verify != nil && !s.verify.waits }

// active reports whether a popup is open: it shows and takes the keys.
func (s *e2eeState) active() bool { return s.verifying() || s.popup != popupNone }

// waiting is what the user should look at next: a notice for the header, or
// "", and the popup that ctrl+v opens for it. popupNone is the verification.
func (s *e2eeState) waiting() (notice string, popup int) {
	switch {
	case s.verify != nil && s.verify.waits:
		return "verification request from " + s.verify.user, popupNone
	case s.key != "" && s.popup != popupKey:
		return "new recovery key", popupKey
	case len(s.warnings) > 0 && s.popup != popupWarnings:
		return "encryption warning", popupWarnings
	case s.ask == popupPassword:
		return "encryption setup needs your password", s.ask
	case s.ask == popupSecurity:
		return "verify this session", s.ask
	}
	return "", popupSecurity
}

// openWaiting opens what waits, or the security menu.
func (s *e2eeState) openWaiting() tea.Cmd {
	_, popup := s.waiting()
	if popup == popupNone {
		s.verify.waits = false
		return nil
	}
	if popup == s.ask {
		s.ask = popupNone
	}
	if popup == popupPassword {
		s.pwFor = pwSetup
		return s.open(popup, "Password: ", "", true)
	}
	return s.open(popup, "", "", false)
}

// startVerify opens the popup of a verification that the user asks for. A
// request that waited gets its turn after it.
func (s *e2eeState) startVerify(user, device string) *verifyState {
	if s.verify != nil {
		s.pending = append([]matrix.VerifyMsg{s.verify.VerifyMsg}, s.pending...)
	}
	s.verify = &verifyState{VerifyMsg: matrix.VerifyMsg{Step: matrix.VerifyWaiting}, user: user, device: device}
	return s.verify
}

// verifyCmd runs an answer in a verification.
func verifyCmd(v *verifyState, action string, f func(ctx context.Context) error) tea.Cmd {
	v.busy = true
	return func() tea.Msg {
		msg := e2eeCmd(action, f)().(e2eeResultMsg)
		msg.verify = v
		return msg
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
func startVerifyCmd(client *matrix.Client, v *verifyState, user, roomID, device string) tea.Cmd {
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
		return e2eeResultMsg{action: "start", txnID: txn, verify: v, err: err}
	}
}

// handleE2EEMsg handles the messages of this file. ok is false for others.
func (m model) handleE2EEMsg(msg tea.Msg) (model, tea.Cmd, bool) {
	s := &m.e2ee
	if m.client == nil { // Late news after logout
		switch msg.(type) {
		case matrix.SecurityMsg, matrix.VerifyMsg, matrix.IdentityWarningMsg, roomTrustMsg, e2eeResultMsg:
			return m, nil, true
		}
		return m, nil, false
	}
	switch msg := msg.(type) {
	case matrix.SecurityMsg:
		s.status = msg
		if msg.Verified {
			s.ask = popupNone
		}
		if msg.RecoveryKey != "" {
			s.key, s.copied = msg.RecoveryKey, ""
			if s.busy { // The user asked for it and waits
				s.open(popupKey, "", "", false)
			}
		}
		if !s.asked && msg.NeedPassword {
			s.asked, s.ask = true, popupPassword
		} else if !s.asked && msg.CrossSigning && !msg.Verified {
			s.asked, s.ask = true, popupSecurity
		}
		return m, roomTrustCmd(m.client, m.openRoom), true

	case matrix.VerifyMsg:
		return m, m.handleVerify(msg), true

	case matrix.IdentityWarningMsg:
		s.warnings = append(s.warnings, msg.Text)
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

// handleVerifyResult ends an answer in a verification. The popup may show
// another one by now, which the result says nothing about.
func (m *model) handleVerifyResult(msg e2eeResultMsg) tea.Cmd {
	s, v := &m.e2ee, msg.verify
	v.busy = false
	if msg.err != nil {
		log.Printf("[CRYPTO] %s: %v", msg.action, msg.err)
		if v == s.verify {
			v.Step, v.Reason = matrix.VerifyCancelled, msg.err.Error()
		}
		return nil
	}
	if msg.action != "start" {
		return nil
	}
	if v.TxnID == "" {
		v.TxnID = msg.txnID
	}
	if v == s.verify {
		return nil
	}
	// Closed before the request was out: take it back
	client := m.client
	s.end(v.TxnID)
	return verifyCmd(v, "cancel", func(ctx context.Context) error { return client.CancelVerification(ctx, v.TxnID, false) })
}

func (m *model) handleE2EEResult(msg e2eeResultMsg) tea.Cmd {
	s := &m.e2ee
	if msg.verify != nil {
		return m.handleVerifyResult(msg)
	}
	if msg.action == "devices" { // Not asked by the open popup, which may be busy
		s.devices = msg.devices
		s.devIdx = clamp(s.devIdx, 0, len(s.devices)-1)
		if msg.err != nil && s.popup == popupDevices {
			s.err = msg.err.Error()
		}
		return nil
	}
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
		if s.popup == popupNone {
			m.status = msg.action + ": " + msg.err.Error()
		}
		s.err = msg.err.Error()
		return nil
	}

	switch msg.action {
	case "unlock", "setup":
		if s.popup != popupKey { // The new recovery key may arrive first
			s.open(popupNone, "", "", false)
		}
		return roomTrustCmd(m.client, m.openRoom)
	case "export", "import":
		if s.popup == popupKeyPass || s.popup == popupKeyAgain { // Else the user went on
			s.open(popupNone, "", "", false)
		}
		m.status = msg.status
	case "rename", "signout":
		s.open(popupDevices, "", "", false)
		return devicesCmd(m.client)
	}
	return nil
}

// handleVerify moves the verification popup to the step the helper reports.
func (m *model) handleVerify(msg matrix.VerifyMsg) tea.Cmd {
	s := &m.e2ee
	if s.ended[msg.TxnID] {
		return nil
	}
	if msg.Step == matrix.VerifyRequested {
		notify := notifyCmd(notification{title: "Verification request", body: msg.UserID + " wants to verify a session with you."})
		if msg.Self(m.client.UserID()) {
			notify = notifyCmd(notification{title: "Verification request", body: "Your session " + msg.DeviceID + " wants to verify this one."})
		}
		if s.verify != nil && s.verify.TxnID != msg.TxnID {
			s.pending = append(s.pending, msg)
			return notify
		}
		s.verify = &verifyState{VerifyMsg: msg, user: msg.UserID, device: msg.DeviceID, waits: true}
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
	if v.waits && msg.Step == matrix.VerifyCancelled { // Nobody looked at it yet
		m.status = msg.Reason
		s.closeVerify()
		return nil
	}
	user, device, qr := v.user, v.device, v.QR
	v.busy = false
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

// closeVerify dismisses the verification popup. The next request waits.
func (s *e2eeState) closeVerify() {
	s.end(s.verify.TxnID)
	s.verify = nil
	if len(s.pending) > 0 {
		next := s.pending[0]
		s.pending = s.pending[1:]
		s.verify = &verifyState{VerifyMsg: next, user: next.UserID, device: next.DeviceID, waits: true}
	}
}

func (s *e2eeState) end(txnID string) {
	if txnID == "" {
		return // Not known yet, see handleVerifyResult
	}
	if s.ended == nil {
		s.ended = make(map[string]bool)
	}
	s.ended[txnID] = true
}

// e2eeKeys handles keys while a popup is open.
func (m model) e2eeKeys(msg tea.Msg) (tea.Model, tea.Cmd) {
	s := &m.e2ee
	if s.verifying() {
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

	case popupRecovery, popupPassword, popupRename, popupVerifyWho, popupKeyFile, popupKeyPass, popupKeyAgain:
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
		if key == "tab" && s.popup == popupKeyFile {
			s.input.SetValue(completePath(s.input.Value()))
			s.input.CursorEnd()
			return m, nil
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
		return startVerifyCmd(client, s.startVerify(client.UserID(), ""), "", "", "")
	case key == "r":
		return s.open(popupRecovery, "Key: ", "", false)
	case key == "u":
		return s.open(popupVerifyWho, "User: ", client.DMPartner(m.openRoom), false)
	case key == "d":
		s.open(popupDevices, "", "", false)
		return devicesCmd(client)
	case key == "n":
		s.open(popupReset, "", "", false)
	case key == "e":
		s.export = true
		var path string
		dir, err := matrix.DownloadDir()
		if err == nil {
			path = filepath.Join(dir, "matrix-keys-"+time.Now().Format("20060102-150405")+".txt")
		}
		return s.open(popupKeyFile, "File: ", path, false)
	case key == "i":
		s.export = false
		dir, err := matrix.DownloadDir()
		if err == nil {
			dir += string(filepath.Separator)
		}
		return s.open(popupKeyFile, "File: ", dir, false)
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
		return startVerifyCmd(m.client, s.startVerify(m.client.UserID(), dev.ID), "", "", dev.ID)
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
	case popupKeyFile:
		if value == "" {
			return nil
		}
		path := cleanPath(value)
		info, err := os.Stat(path)
		switch {
		case s.export && err == nil:
			s.err = "This file exists already: pick another name"
			return nil
		case s.export: // Writing it tells what else is wrong
		case err != nil:
			s.err = err.Error()
			return nil
		case !info.Mode().IsRegular():
			s.err = "Not a file: " + path
			return nil
		}
		s.path = path
		return s.open(popupKeyPass, "Passphrase: ", "", true)
	case popupKeyPass:
		pass := s.input.Value()
		if pass == "" {
			s.err = "Enter a passphrase"
			return nil
		}
		if s.export {
			cmd := s.open(popupKeyAgain, "Again: ", "", true)
			s.pass = pass
			return cmd
		}
		s.busy, s.err = true, ""
		return importKeysCmd(client, s.path, pass)
	case popupKeyAgain:
		pass := s.input.Value()
		if pass != s.pass {
			cmd := s.open(popupKeyPass, "Passphrase: ", "", true)
			s.err = "The passphrases differ, enter them again"
			return cmd
		}
		s.busy, s.err = true, ""
		return exportKeysCmd(client, s.path, pass)
	}
	return nil
}

func exportKeysCmd(client *matrix.Client, path, pass string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), keyFileTimeout)
		defer cancel()
		count, err := client.ExportKeys(ctx, path, pass)
		return e2eeResultMsg{action: "export", err: err, status: "Exported " + plural(count, "room key") + " to " + path}
	}
}

func importKeysCmd(client *matrix.Client, path, pass string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), keyFileTimeout)
		defer cancel()
		count, total, err := client.ImportKeys(ctx, path, pass)
		return e2eeResultMsg{action: "import", err: err, status: fmt.Sprintf("Imported %d of %s", count, plural(total, "room key"))}
	}
}

// verifyUser asks another user to verify, in roomID if it is a chat with them.
func (m *model) verifyUser(user, roomID string) tea.Cmd {
	if m.client.DMPartner(roomID) != user {
		roomID = ""
	}
	m.e2ee.open(popupNone, "", "", false)
	return startVerifyCmd(m.client, m.e2ee.startVerify(user, ""), user, roomID, "")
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
			return nil // The request is not out yet: its result cancels it
		}
		return verifyCmd(v, "cancel", func(ctx context.Context) error { return client.CancelVerification(ctx, txn, false) })
	}
	if v.busy {
		return nil // A second answer would fail, and end a good verification
	}

	switch v.Step {
	case matrix.VerifyRequested:
		if key == "y" || key == "enter" {
			return verifyCmd(v, "accept", func(ctx context.Context) error { return client.AcceptVerification(ctx, txn) })
		}
	case matrix.VerifyReady:
		switch {
		case key == "s" && v.SAS:
			return verifyCmd(v, "sas", func(ctx context.Context) error { return client.StartSAS(ctx, txn) })
		case key == "c" && v.QR != nil:
			v.showQR = !v.showQR
		}
	case matrix.VerifySAS:
		switch {
		case key == "y" && !v.confirmed:
			v.confirmed = true
			return verifyCmd(v, "confirm", func(ctx context.Context) error { return client.ConfirmSAS(ctx, txn) })
		case key == "n":
			v.Step, v.Reason = matrix.VerifyCancelled, "You said the emoji did not match. Nobody was verified."
			return verifyCmd(v, "mismatch", func(ctx context.Context) error { return client.CancelVerification(ctx, txn, true) })
		}
	case matrix.VerifyScanned:
		switch key {
		case "y":
			return verifyCmd(v, "confirm", func(ctx context.Context) error { return client.ConfirmQRScanned(ctx, txn) })
		case "n":
			v.Step, v.Reason = matrix.VerifyCancelled, "The other device did not confirm. Nobody was verified."
			return verifyCmd(v, "mismatch", func(ctx context.Context) error { return client.CancelVerification(ctx, txn, true) })
		}
	}
	return nil
}

// oauthAccount reports a login through OAuth (MAS): the server may want an
// approval in the browser instead of the password.
func oauthAccount() bool { return config.CurrentAccount().RefreshToken != "" }

// copyText copies to the system clipboard, or through the terminal (OSC 52)
// when there is none, for example over SSH.
func copyText(s string) (string, tea.Cmd) {
	if err := clipboard.WriteAll(s); err == nil {
		return "Copied to the clipboard.", nil
	}
	return "Sent to the terminal clipboard (OSC 52).", tea.SetClipboard(s)
}
