package ui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"git.punjwani.pm/Mattia/MxTUI/internal/config"
	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
)

func sendMsg(t *testing.T, m model, msg tea.Msg) (model, tea.Cmd) {
	t.Helper()
	next, cmd := m.Update(msg)
	return next.(model), cmd
}

func TestIncomingVerificationFlow(t *testing.T) {
	m := testModel(t)
	m, _ = sendMsg(t, m, matrix.VerifyMsg{TxnID: "t1", Step: matrix.VerifyRequested, UserID: "@bob:example.org", DeviceID: "BOB"})
	m, _ = press(t, m, "ctrl+v")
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
	m, _ = press(t, m, "ctrl+v")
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
	m, _ = press(t, m, "ctrl+v", "n") // Decline the first
	if m.e2ee.verify == nil || m.e2ee.verify.TxnID != "t2" {
		t.Fatal("queued request should be next")
	}
	if _, cmd := press(t, m, "n"); cmd != nil || m.e2ee.active() {
		t.Error("the next request took a key before it was opened")
	}
}

func TestUnverifiedSessionNoticeOnce(t *testing.T) {
	m := testModel(t)
	m, _ = sendMsg(t, m, matrix.SecurityMsg{Ready: true, CrossSigning: true})
	if m.e2ee.active() || !strings.Contains(m.render(), "verify this session: press ctrl+v") {
		t.Fatal("an unverified session should show a notice, not a popup")
	}
	if !strings.Contains(m.BaseView(), "unverified session") {
		t.Error("banner missing")
	}
	m, _ = press(t, m, "ctrl+v")
	if m.e2ee.popup != popupSecurity || !strings.Contains(m.render(), "Verify this session") {
		t.Fatal("ctrl+v should open the security popup")
	}
	m, _ = press(t, m, "esc")
	m, _ = sendMsg(t, m, matrix.SecurityMsg{Ready: true, CrossSigning: true})
	if notice, _ := m.e2ee.waiting(); notice != "" {
		t.Error("the notice comes back")
	}
}

func TestRecoveryKeyShownOnce(t *testing.T) {
	m := testModel(t)
	m, _ = sendMsg(t, m, matrix.SecurityMsg{Ready: true, CrossSigning: true, Verified: true, RecoveryKey: "EsTz abcd"})
	m, _ = press(t, m, "j", "enter") // Meant for the room list
	if m.e2ee.key == "" || !strings.Contains(m.render(), "new recovery key") {
		t.Fatal("a stray key dismissed the only display of the recovery key")
	}
	m, _ = press(t, m, "ctrl+v")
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
	m, _ = press(t, m, "ctrl+v")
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
	m, _ = press(t, m, "ctrl+v", "n", "y", "pw", "enter")
	m, _ = sendMsg(t, m, matrix.SecurityMsg{Ready: true, CrossSigning: true, Verified: true, RecoveryKey: "new key"})
	m, _ = sendMsg(t, m, e2eeResultMsg{action: "setup"})
	if m.e2ee.popup != popupKey {
		t.Error("the reset result closed the recovery key popup")
	}
}

// Whatever is open, news about encryption never takes the keys.
func TestNewsNeverTakesKeys(t *testing.T) {
	news := func(m model) model {
		m = feed(m, matrix.SecurityMsg{Ready: true, NeedPassword: true})
		m = feed(m, matrix.IdentityWarningMsg{Text: "bob changed keys"})
		m = feed(m, matrix.SecurityMsg{Ready: true, CrossSigning: true, RecoveryKey: "new key"})
		return feed(m, matrix.VerifyMsg{TxnID: "t1", Step: matrix.VerifyRequested, UserID: "@eve:example.org"})
	}
	m := roomWithTimeline(t, bobMsg)
	m, _ = update(t, m, "i", "hel")
	m, _ = update(t, news(m), "n", "y", "lo")
	if m.composer.Value() != "helnylo" || m.e2ee.active() {
		t.Errorf("composer: %q", m.composer.Value())
	}
	m = news(roomWithTimeline(t, bobMsg))
	m, _ = press(t, m, "j", "k", "y", "enter")
	if m.e2ee.active() || !m.e2ee.verify.waits {
		t.Error("a key for the timeline answered the request")
	}
	m, _ = press(t, m, "ctrl+v", "esc", "ctrl+v") // Closed: on to the next
	if m.e2ee.popup != popupKey {
		t.Errorf("popup %d, want the recovery key", m.e2ee.popup)
	}
	m, _ = press(t, m, "enter", "ctrl+v")
	if m.e2ee.popup != popupWarnings {
		t.Errorf("popup %d, want the warning", m.e2ee.popup)
	}
	m, _ = press(t, m, "enter", "ctrl+v")
	if m.e2ee.popup != popupPassword {
		t.Errorf("popup %d, want the password prompt", m.e2ee.popup)
	}

	// A popup the user opened stays
	m = testModel(t)
	m, _ = press(t, m, "ctrl+v", "r", "EsT")
	m, _ = press(t, news(m), "y")
	if m.e2ee.popup != popupRecovery || m.e2ee.input.Value() != "EsTy" {
		t.Errorf("popup %d with %q", m.e2ee.popup, m.e2ee.input.Value())
	}
}

func verifying(m model) string {
	if m.e2ee.verify == nil {
		return "none"
	}
	return m.e2ee.verify.user + " " + m.e2ee.verify.TxnID + " " + []string{"requested", "waiting", "ready", "sas", "scanned", "done", "cancelled"}[m.e2ee.verify.Step]
}

// Results and late steps only touch the verification they belong to.
func TestVerifyResultsStayApart(t *testing.T) {
	bob, carol := "@bob:example.org", "@carol:example.org"
	request := func(m model, txn, user string) model {
		return feed(m, matrix.VerifyMsg{TxnID: txn, Step: matrix.VerifyRequested, UserID: user})
	}

	m := testModel(t)
	m.verifyUser(bob, "")
	first := m.e2ee.verify
	m, _ = press(t, m, "esc")
	m, cmd := sendMsg(t, m, e2eeResultMsg{action: "start", txnID: "A", verify: first})
	if got := verifying(m); got != "none" || cmd == nil {
		t.Errorf("closed before the request was out: %s, taken back: %v", got, cmd != nil)
	}
	m.verifyUser(carol, "")
	m = feed(m, matrix.VerifyMsg{TxnID: "A", Step: matrix.VerifyCancelled})
	if got := verifying(m); got != carol+"  waiting" {
		t.Errorf("the end of A hit the next one: %s", got)
	}

	m = request(request(testModel(t), "A", bob), "B", carol)
	first = m.e2ee.verify
	m, _ = press(t, m, "ctrl+v", "esc")
	m = feed(m, e2eeResultMsg{action: "cancel", verify: first, err: errors.New("unknown transaction")})
	if got := verifying(m); got != carol+" B requested" {
		t.Errorf("a failed cancel of A ended B: %s", got)
	}

	m = request(testModel(t), "A", bob)
	m, _ = press(t, m, "ctrl+v", "y")
	if _, cmd := press(t, m, "y"); cmd != nil {
		t.Error("accept runs twice: the second one fails and ends the verification")
	}

	m = request(testModel(t), "A", bob)
	m = feed(m, matrix.VerifyMsg{TxnID: "A", Step: matrix.VerifyCancelled, Reason: "Another device answered the request."})
	if got := verifying(m); got != "none" || m.status == "" {
		t.Errorf("a request answered elsewhere still waits: %s", got)
	}

	// A request that waits is not lost when the user starts one
	m = request(testModel(t), "A", bob)
	m.verifyUser(carol, "")
	m = feed(m, matrix.VerifyMsg{TxnID: "C", Step: matrix.VerifyDone})
	m, _ = press(t, m, "enter")
	if got := verifying(m); got != bob+" A requested" {
		t.Errorf("the waiting request is gone: %s", got)
	}
}

func TestSecurityNewsAfterLogout(t *testing.T) {
	m := feed(testModel(t), logoutResultMsg{})
	m = feed(m, matrix.VerifyMsg{TxnID: "A", Step: matrix.VerifyRequested, UserID: "@bob:example.org"})
	m = feed(m, matrix.SecurityMsg{Ready: true, RecoveryKey: "key"})
	if m.e2ee.verify != nil || m.e2ee.key != "" {
		t.Error("news of the old login kept")
	}
}

func TestResetAsksFirst(t *testing.T) {
	m := testModel(t)
	m, _ = sendMsg(t, m, matrix.SecurityMsg{Ready: true, CrossSigning: true})
	m, _ = press(t, m, "ctrl+v")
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
	m, _ = press(t, m, "ctrl+v")
	m, _ = press(t, m, "n", "y", "bad", "enter")
	m, _ = sendMsg(t, m, e2eeResultMsg{action: "setup", err: matrix.ErrNeedPassword})
	if m.e2ee.pwFor != pwReset || !strings.Contains(m.render(), "replaces your recovery key") {
		t.Fatalf("re-prompt lost the reset text, pwFor=%d", m.e2ee.pwFor)
	}
}

func TestVerifySelectedDevice(t *testing.T) {
	m := testModel(t)
	m, _ = sendMsg(t, m, matrix.SecurityMsg{Ready: true, CrossSigning: true})
	m, _ = press(t, m, "ctrl+v")
	m, _ = press(t, m, "d")
	m, _ = sendMsg(t, m, e2eeResultMsg{action: "devices", devices: []matrix.Device{{ID: "ME", Current: true}, {ID: "PHONE"}, {ID: "LAPTOP"}}})
	if _, cmd := press(t, m, "v"); cmd != nil {
		t.Fatal("verifying the current session must not start")
	}
	m, cmd := press(t, m, "j", "j", "v")
	if cmd == nil || m.e2ee.verify == nil || m.e2ee.verify.device != "LAPTOP" {
		t.Fatalf("v should ask LAPTOP: %+v", m.e2ee.verify)
	}
	m, _ = sendMsg(t, m, e2eeResultMsg{action: "start", txnID: "t1", verify: m.e2ee.verify})
	if m.e2ee.verify.TxnID != "t1" || !strings.Contains(m.render(), "Waiting for your other session LAPTOP") {
		t.Fatalf("waiting popup lost the device: %+v", m.e2ee.verify)
	}
}

func TestOAuthResetApproval(t *testing.T) {
	m := testModel(t)
	config.AppCredentials.Account.RefreshToken = "refresh"
	defer func() { config.AppCredentials.Account.RefreshToken = "" }()
	m, _ = sendMsg(t, m, matrix.SecurityMsg{Ready: true, CrossSigning: true})
	m, _ = press(t, m, "ctrl+v")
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
	m, _ = press(t, m, "ctrl+v")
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

func TestRoomKeyFilePrompts(t *testing.T) {
	m := testModel(t)
	dir := t.TempDir()
	config.AppConfig.App.DownloadDir = dir
	t.Cleanup(func() { config.AppConfig.App.DownloadDir = "" })
	old := filepath.Join(dir, "old keys.txt")
	if err := os.WriteFile(old, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	m, _ = sendMsg(t, m, matrix.SecurityMsg{Ready: true, CrossSigning: true, Verified: true})

	// Export: a free file, then the passphrase twice
	m, _ = press(t, m, "ctrl+v", "e")
	s := &m.e2ee
	if s.popup != popupKeyFile || filepath.Dir(s.input.Value()) != dir {
		t.Fatalf("popup %d proposes %q", s.popup, s.input.Value())
	}
	file := s.input.Value()
	s.input.SetValue(old)
	m, _ = press(t, m, "enter")
	if s = &m.e2ee; s.popup != popupKeyFile || s.err == "" {
		t.Error("export accepts a file that exists")
	}
	s.input.SetValue(file)
	m, _ = press(t, m, "enter", "enter")
	if s = &m.e2ee; s.popup != popupKeyPass || s.err == "" {
		t.Fatalf("popup %d accepts an empty passphrase", s.popup)
	}
	m, _ = press(t, m, "a", "b", "enter", "a", "enter")
	if s = &m.e2ee; s.popup != popupKeyPass || s.busy || !strings.Contains(s.err, "differ") {
		t.Fatalf("different passphrases: popup %d, busy %v, %q", s.popup, s.busy, s.err)
	}
	m, _ = press(t, m, "a", "b", "enter")
	if m.e2ee.popup != popupKeyAgain || m.e2ee.input.EchoMode != textinput.EchoPassword {
		t.Error("the passphrase is not asked again, hidden")
	}
	m, cmd := press(t, m, "a", "b", "enter")
	if !m.e2ee.busy || cmd == nil {
		t.Fatal("the export did not start")
	}
	m, _ = sendMsg(t, m, e2eeResultMsg{action: "export", err: errors.New("disk full")})
	if s = &m.e2ee; s.popup != popupKeyAgain || s.busy || s.err != "disk full" {
		t.Errorf("failed export: popup %d, %q", s.popup, s.err)
	}
	m, _ = press(t, m, "enter")
	m, _ = sendMsg(t, m, e2eeResultMsg{action: "export", status: "Exported 3 room keys"})
	if m.e2ee.active() || m.status != "Exported 3 room keys" || m.e2ee.pass != "" {
		t.Errorf("after the export: popup %d, status %q", m.e2ee.popup, m.status)
	}

	// Import: tab completes the file, the passphrase is asked once
	m, _ = press(t, m, "ctrl+v", "i", "tab")
	if got := m.e2ee.input.Value(); got != old {
		t.Errorf("tab completes to %q, want %q", got, old)
	}
	m, _ = press(t, m, "enter", "a")
	if m.e2ee.popup != popupKeyPass || m.e2ee.input.EchoMode != textinput.EchoPassword {
		t.Fatal("the passphrase is not hidden")
	}
	if m, cmd = press(t, m, "enter"); !m.e2ee.busy || cmd == nil {
		t.Error("the import did not start")
	}
}
