package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/MattiaPun/MxTUI/internal/config"
	"github.com/MattiaPun/MxTUI/internal/matrix"
)

func sendMsg(t *testing.T, m model, msg tea.Msg) (model, tea.Cmd) {
	t.Helper()
	next, cmd := m.Update(msg)
	return next.(model), cmd
}

func TestIncomingVerificationFlow(t *testing.T) {
	m := testModel(t)
	m, _ = sendMsg(t, m, matrix.VerifyMsg{TxnID: "t1", Step: matrix.VerifyRequested, UserID: "@bob:example.org", DeviceID: "BOB"})
	if m.e2ee.verify == nil || !strings.Contains(m.render(), "wants to verify you") {
		t.Fatal("request popup not shown")
	}

	// Keys go to the popup, not the room list
	m, cmd := press(t, m, "y")
	if cmd == nil {
		t.Fatal("accept should run a command")
	}

	m, _ = sendMsg(t, m, matrix.VerifyMsg{TxnID: "t1", Step: matrix.VerifyReady, SAS: true})
	if !strings.Contains(m.render(), "Compare emoji") || m.e2ee.verify.user != "@bob:example.org" {
		t.Fatalf("ready popup lost the user: %+v", m.e2ee.verify)
	}

	var emojis []matrix.SASEmoji
	for _, name := range []string{"Dog", "Cat", "Lion", "Horse", "Unicorn", "Pig", "Elephant"} {
		emojis = append(emojis, matrix.SASEmoji{Emoji: "*", Name: name})
	}
	m, _ = sendMsg(t, m, matrix.VerifyMsg{TxnID: "t1", Step: matrix.VerifySAS, Emojis: emojis, Decimals: []int{1, 2, 3}})
	view := m.render()
	for _, name := range []string{"Dog", "Unicorn", "Elephant"} {
		if !strings.Contains(view, name) {
			t.Errorf("emoji name %s missing", name)
		}
	}

	m, cmd = press(t, m, "y")
	if cmd == nil || !m.e2ee.verify.confirmed || !strings.Contains(m.render(), "Waiting for the other side") {
		t.Fatal("confirm should wait for the other side")
	}
	if _, cmd = press(t, m, "y"); cmd != nil {
		t.Error("confirming twice sends twice")
	}

	m, _ = sendMsg(t, m, matrix.VerifyMsg{TxnID: "t1", Step: matrix.VerifyDone})
	if !strings.Contains(m.render(), "is verified") {
		t.Fatal("done popup not shown")
	}
	m, _ = press(t, m, "enter")
	if m.e2ee.active() {
		t.Error("popup should close")
	}
}

func TestSASMismatchCancels(t *testing.T) {
	m := testModel(t)
	m, _ = sendMsg(t, m, matrix.VerifyMsg{TxnID: "t1", Step: matrix.VerifyRequested, UserID: "@me:example.org", DeviceID: "OTHER"})
	if !strings.Contains(m.render(), "Your session OTHER wants to verify this one") {
		t.Fatal("self verification text")
	}
	m, _ = sendMsg(t, m, matrix.VerifyMsg{TxnID: "t1", Step: matrix.VerifySAS, Decimals: []int{1234, 5678, 9012}})
	if !strings.Contains(m.render(), "1234  5678  9012") {
		t.Fatal("decimal fallback not shown")
	}
	m, cmd := press(t, m, "n")
	if cmd == nil || m.e2ee.verify.Step != matrix.VerifyCancelled {
		t.Fatal("mismatch must cancel")
	}
	// The helper's own cancel callback arrives later and keeps the popup
	m, _ = sendMsg(t, m, matrix.VerifyMsg{TxnID: "t1", Step: matrix.VerifyCancelled, Reason: "The emoji did not match."})
	if !strings.Contains(m.render(), "did not match") {
		t.Error("cancel reason missing")
	}
}

func TestSecondRequestWaits(t *testing.T) {
	m := testModel(t)
	m, _ = sendMsg(t, m, matrix.VerifyMsg{TxnID: "t1", Step: matrix.VerifyRequested, UserID: "@bob:example.org"})
	m, _ = sendMsg(t, m, matrix.VerifyMsg{TxnID: "t2", Step: matrix.VerifyRequested, UserID: "@carol:example.org"})
	if m.e2ee.verify.TxnID != "t1" || len(m.e2ee.pending) != 1 {
		t.Fatalf("second request should queue: %+v", m.e2ee)
	}
	m, _ = press(t, m, "n") // Decline the first
	if m.e2ee.verify == nil || m.e2ee.verify.TxnID != "t2" {
		t.Fatal("queued request should show next")
	}
}

func TestUnverifiedSessionOpensSecurityOnce(t *testing.T) {
	m := testModel(t)
	m, _ = sendMsg(t, m, matrix.SecurityMsg{Ready: true, CrossSigning: true})
	if m.e2ee.popup != popupSecurity || !strings.Contains(m.render(), "Verify this session") {
		t.Fatal("unverified session should open the security popup")
	}
	if !strings.Contains(m.BaseView(), "unverified session") {
		t.Error("banner missing")
	}
	m, _ = press(t, m, "esc")
	m, _ = sendMsg(t, m, matrix.SecurityMsg{Ready: true, CrossSigning: true})
	if m.e2ee.popup != popupNone {
		t.Error("the popup opens only once")
	}
}

func TestRecoveryKeyShownOnce(t *testing.T) {
	m := testModel(t)
	m, _ = sendMsg(t, m, matrix.SecurityMsg{Ready: true, CrossSigning: true, Verified: true, RecoveryKey: "EsTz abcd"})
	if m.e2ee.popup != popupKey || !strings.Contains(m.render(), "EsTz abcd") {
		t.Fatal("recovery key popup")
	}
	m, _ = press(t, m, "enter")
	if m.e2ee.key != "" || m.e2ee.popup != popupNone {
		t.Error("the key must be forgotten after closing")
	}
}

func TestRecoveryInputSubmits(t *testing.T) {
	m := testModel(t)
	m, _ = sendMsg(t, m, matrix.SecurityMsg{Ready: true, CrossSigning: true})
	m, _ = press(t, m, "r")
	if m.e2ee.popup != popupRecovery {
		t.Fatal("r opens the recovery prompt")
	}
	m, _ = press(t, m, "EsTz", "enter")
	if !m.e2ee.busy {
		t.Error("enter should submit the key")
	}
}

func TestQRBlock(t *testing.T) {
	block := qrBlock([]byte("MATRIX\x02\x00\x00\x20" + strings.Repeat("k", 112)))
	lines := strings.Split(block, "\n")
	width := lipgloss.Width(lines[0])
	if width < 25 || len(lines) != (width+1)/2 {
		t.Errorf("QR block %d wide, %d rows", width, len(lines))
	}
}

func TestResetKeepsNewRecoveryKey(t *testing.T) {
	m := testModel(t)
	m, _ = sendMsg(t, m, matrix.SecurityMsg{Ready: true, CrossSigning: true, Verified: true, RecoveryKey: "new key"})
	m, _ = sendMsg(t, m, e2eeResultMsg{action: "setup"})
	if m.e2ee.popup != popupKey {
		t.Error("the reset result closed the recovery key popup")
	}
}

func TestAutoPopupWaitsWhileTyping(t *testing.T) {
	m := roomWithTimeline(t, bobMsg)
	m, _ = update(t, m, "i", "hel")
	m, _ = sendMsg(t, m, matrix.SecurityMsg{Ready: true, CrossSigning: true})
	m, _ = sendMsg(t, m, matrix.VerifyMsg{TxnID: "t1", Step: matrix.VerifyRequested, UserID: "@bob:example.org"})
	// "n" would start a reset in the security popup, "y" accept the request
	m, _ = update(t, m, "n", "y", "lo")
	if m.composer.Value() != "helnylo" || m.e2ee.verify.Step != matrix.VerifyRequested {
		t.Fatalf("the popup took the keys: value=%q", m.composer.Value())
	}
	if strings.Contains(m.render(), "wants to verify you") {
		t.Error("popup shown over the composer")
	}
	m, _ = update(t, m, "esc")
	if !strings.Contains(m.render(), "wants to verify you") {
		t.Error("popup should show once the composer is left")
	}
}

func TestResetAsksFirst(t *testing.T) {
	m := testModel(t)
	m, _ = sendMsg(t, m, matrix.SecurityMsg{Ready: true, CrossSigning: true})
	m, _ = press(t, m, "n")
	if m.e2ee.popup != popupReset {
		t.Fatalf("reset should ask first, popup=%d", m.e2ee.popup)
	}
	m, _ = press(t, m, "n")
	if m.e2ee.popup != popupSecurity {
		t.Fatal("n should cancel the reset")
	}
	m, _ = press(t, m, "n", "y")
	if m.e2ee.popup != popupPassword || m.e2ee.pwFor != pwReset {
		t.Fatal("y should ask for the password")
	}
}

func TestWrongPasswordKeepsResetText(t *testing.T) {
	m := testModel(t)
	m, _ = sendMsg(t, m, matrix.SecurityMsg{Ready: true, CrossSigning: true})
	m, _ = press(t, m, "n", "y", "bad", "enter")
	m, _ = sendMsg(t, m, e2eeResultMsg{action: "setup", err: matrix.ErrNeedPassword})
	if m.e2ee.pwFor != pwReset || !strings.Contains(m.render(), "replaces your recovery key") {
		t.Fatalf("re-prompt lost the reset text, pwFor=%d", m.e2ee.pwFor)
	}
}

func TestVerifySelectedDevice(t *testing.T) {
	m := testModel(t)
	m, _ = sendMsg(t, m, matrix.SecurityMsg{Ready: true, CrossSigning: true})
	m, _ = press(t, m, "d")
	m, _ = sendMsg(t, m, e2eeResultMsg{action: "devices", devices: []matrix.Device{{ID: "ME", Current: true}, {ID: "PHONE"}, {ID: "LAPTOP"}}})
	if _, cmd := press(t, m, "v"); cmd != nil {
		t.Fatal("verifying the current session must not start")
	}
	m, cmd := press(t, m, "j", "j", "v")
	if cmd == nil || m.e2ee.verify == nil || m.e2ee.verify.device != "LAPTOP" {
		t.Fatalf("v should ask LAPTOP: %+v", m.e2ee.verify)
	}
	m, _ = sendMsg(t, m, e2eeResultMsg{action: "start", txnID: "t1"})
	if m.e2ee.verify.TxnID != "t1" || !strings.Contains(m.render(), "Waiting for your other session LAPTOP") {
		t.Fatalf("waiting popup lost the device: %+v", m.e2ee.verify)
	}
}

func TestOAuthResetApproval(t *testing.T) {
	m := testModel(t)
	config.AppCredentials.Account.RefreshToken = "refresh"
	defer func() { config.AppCredentials.Account.RefreshToken = "" }()
	m, _ = sendMsg(t, m, matrix.SecurityMsg{Ready: true, CrossSigning: true})
	m, cmd := press(t, m, "n", "y")
	if cmd == nil || m.e2ee.popup == popupPassword || !m.e2ee.busy {
		t.Fatal("an OAuth account should try the reset before asking for a password")
	}
	approve := &matrix.NeedApprovalError{URL: "https://auth.example.org/account"}
	m, cmd = sendMsg(t, m, e2eeResultMsg{action: "setup", err: approve})
	if m.e2ee.popup != popupApprove || cmd == nil || !strings.Contains(m.render(), "https://auth.example.org/account") {
		t.Fatal("approval popup should show the link and open the browser")
	}
	m, cmd = press(t, m, "enter")
	if cmd == nil || !m.e2ee.busy {
		t.Fatal("enter should retry the reset")
	}
	m, _ = sendMsg(t, m, e2eeResultMsg{action: "setup", err: approve})
	if m.e2ee.popup != popupApprove || !strings.Contains(m.render(), "Not approved yet") {
		t.Fatal("a retry before the approval should say so")
	}
	m, _ = sendMsg(t, m, e2eeResultMsg{action: "setup"})
	if m.e2ee.popup != popupNone {
		t.Errorf("popup %d after the reset", m.e2ee.popup)
	}
}

func TestOAuthSignOutOnAccountPage(t *testing.T) {
	m := testModel(t)
	config.AppCredentials.Account.RefreshToken = "refresh"
	defer func() { config.AppCredentials.Account.RefreshToken = "" }()
	m, _ = sendMsg(t, m, matrix.SecurityMsg{Ready: true, CrossSigning: true})
	m, _ = press(t, m, "d")
	m, _ = sendMsg(t, m, e2eeResultMsg{action: "devices", devices: []matrix.Device{{ID: "ME", Current: true}, {ID: "PHONE"}}})
	m, cmd := press(t, m, "j", "x")
	if cmd == nil || m.e2ee.popup != popupDevices {
		t.Fatal("x should go to the server first, not ask for a password")
	}
	m, _ = sendMsg(t, m, e2eeResultMsg{action: "signout", err: &matrix.NeedApprovalError{URL: "https://auth.example.org/account?action=org.matrix.session_end&device_id=PHONE"}})
	if !strings.Contains(m.render(), "Sign out PHONE") {
		t.Fatal("approval popup for the sign-out")
	}
	m, cmd = press(t, m, "enter")
	if m.e2ee.popup != popupDevices || cmd == nil {
		t.Error("enter should reload the session list")
	}
}
