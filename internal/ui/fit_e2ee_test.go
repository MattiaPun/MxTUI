package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
	"github.com/charmbracelet/x/ansi"
)

var testQR = []byte("MATRIX\x02\x00\x00\x20" + strings.Repeat("k", 112))

// Every encryption popup stays inside the terminal and shows its hints.
func TestE2EEPopupsFit(t *testing.T) {
	long := strings.Repeat("long 日本 ", 40)
	user := "@" + strings.Repeat("u", 200) + ":example.org"
	var devices []matrix.Device
	for i := range 50 {
		devices = append(devices, matrix.Device{ID: fmt.Sprintf("DEVICEID%02d", i), Name: long, Current: i == 25, Verified: i%2 == 0, LastSeen: time.Now()})
	}
	var emojis []matrix.SASEmoji
	for _, name := range []string{"Headphones", "Strawberry", "Thumbs Up", "Aeroplane", "Hourglass", "Paperclip", "Smiley"} {
		emojis = append(emojis, matrix.SASEmoji{Emoji: "🐶", Name: name})
	}
	verify := func(v matrix.VerifyMsg, change ...func(*verifyState)) func(*e2eeState) {
		return func(s *e2eeState) {
			s.verify = &verifyState{VerifyMsg: v, user: user, device: "DEVICE"}
			for _, f := range change {
				f(s.verify)
			}
		}
	}
	popup := func(kind int, change ...func(*e2eeState)) func(*e2eeState) {
		return func(s *e2eeState) {
			s.open(kind, "Prompt: ", long, false)
			s.err, s.target, s.devices, s.devIdx = long, long, devices, 25
			s.key = strings.TrimSpace(strings.Repeat("EsTz ", 12))
			s.url = "https://example.org/account?" + strings.Repeat("x", 900)
			s.copied = "Sent to the terminal clipboard (OSC 52)."
			s.warnings = []string{long, long, long, long}
			s.status = matrix.SecurityMsg{Ready: true, CrossSigning: true, Backup: "12", Err: long}
			for _, f := range change {
				f(s)
			}
		}
	}

	tests := []struct {
		name  string
		setup func(*e2eeState)
		want  []string
	}{
		{"security", popup(popupSecurity), []string{"[n] New recovery key", "[e] Export", "[i] Import", "[esc] Skip"}},
		{"starting", popup(popupSecurity, func(s *e2eeState) { s.status = matrix.SecurityMsg{} }), []string{"[esc] Close"}},
		{"recovery", popup(popupRecovery), []string{"Prompt:", "[enter] OK", "[esc] Cancel"}},
		{"setup", popup(popupPassword), []string{"Prompt:", "[esc] Cancel"}},
		{"reset password", popup(popupPassword, func(s *e2eeState) { s.pwFor = pwReset }), []string{"Prompt:", "[esc] Cancel"}},
		{"sign out", popup(popupPassword, func(s *e2eeState) { s.pwFor = pwSignOut }), []string{"Prompt:", "[esc] Cancel"}},
		{"key", popup(popupKey), []string{"EsTz", "[c] Copy", "[enter] I saved it"}},
		{"devices", popup(popupDevices), []string{"> ", "(this", "DEVICEID25", "[v] Verify", "[esc] Close"}},
		{"no devices", popup(popupDevices, func(s *e2eeState) { s.devices = nil }), []string{"Could not load", "[esc] Close"}},
		{"rename", popup(popupRename), []string{"Prompt:", "[esc] Cancel"}},
		{"who", popup(popupVerifyWho), []string{"Prompt:", "[esc] Cancel"}},
		{"key file", popup(popupKeyFile), []string{"Import room keys", "Prompt:", "[tab] Complete", "[esc] Cancel"}},
		{"new key file", popup(popupKeyFile, func(s *e2eeState) { s.export = true }), []string{"Export room keys", "Prompt:", "[enter] Next", "[esc] Cancel"}},
		{"key file passphrase", popup(popupKeyPass), []string{"Prompt:", "[enter] OK", "[esc] Cancel"}},
		{"new passphrase", popup(popupKeyPass, func(s *e2eeState) { s.export = true }), []string{"Prompt:", "[enter] Next", "[esc] Cancel"}},
		{"passphrase again", popup(popupKeyAgain, func(s *e2eeState) { s.export = true }), []string{"Prompt:", "again", "[enter] OK", "[esc] Cancel"}},
		{"approve", popup(popupApprove), []string{"[enter] Done", "[c] Copy link", "[esc] Cancel"}},
		{"reset", popup(popupReset), []string{"[y] Reset", "[n] Cancel"}},
		{"busy", popup(popupReset, func(s *e2eeState) { s.busy = true }), []string{"Working..."}},
		{"warnings", popup(popupWarnings), []string{"[enter] I understand", "3 more"}},
		{"request", verify(matrix.VerifyMsg{Step: matrix.VerifyRequested}), []string{"[y] Accept", "[n] Decline"}},
		{"waiting", verify(matrix.VerifyMsg{Step: matrix.VerifyWaiting}), []string{"[esc] Cancel"}},
		{"ready", verify(matrix.VerifyMsg{Step: matrix.VerifyReady, SAS: true, QR: testQR}), []string{"[s] Compare", "[c] Show", "[esc] Cancel"}},
		{"code", verify(matrix.VerifyMsg{Step: matrix.VerifyReady, SAS: true, QR: testQR}, func(v *verifyState) { v.showQR = true }), []string{"[c] ", "[esc] Cancel"}},
		{"emoji", verify(matrix.VerifyMsg{Step: matrix.VerifySAS, Emojis: emojis}), []string{"Headphones", "Thumbs Up", "Smiley", "[y] They match", "[n] They don't match", "[esc] Cancel"}},
		{"numbers", verify(matrix.VerifyMsg{Step: matrix.VerifySAS, Decimals: []int{1, 22, 9191}}), []string{"0001  0022  9191", "[y] They match"}},
		{"confirmed", verify(matrix.VerifyMsg{Step: matrix.VerifySAS, Emojis: emojis}, func(v *verifyState) { v.confirmed = true }), []string{"Smiley", "Waiting for the other side"}},
		{"scanned", verify(matrix.VerifyMsg{Step: matrix.VerifyScanned}), []string{"[y] Yes", "[n] No"}},
		{"done", verify(matrix.VerifyMsg{Step: matrix.VerifyDone}), []string{"verified.", "[enter] Close"}},
		{"cancelled", verify(matrix.VerifyMsg{Step: matrix.VerifyCancelled, Reason: strings.Repeat(long, 5)}), []string{"[enter] Close"}},
	}
	for _, size := range [][2]int{{minWidth, minHeight}, {80, 24}, {140, 40}} {
		for _, tt := range tests {
			m := testModel(t)
			tt.setup(&m.e2ee)
			m = resize(m, size[0], size[1])
			fills(t, tt.name, m)
			box := m.e2eePopup()
			if w, h := lipgloss.Size(box); w > size[0] || h > size[1] {
				t.Errorf("%s at %v: popup is %dx%d", tt.name, size, w, h)
			}
			view := ansi.Strip(m.render())
			for _, want := range tt.want {
				if !strings.Contains(view, want) {
					t.Errorf("%s at %v lacks %q:\n%s", tt.name, size, want, ansi.Strip(box))
				}
			}
			if testing.Verbose() {
				t.Logf("%s at %v\n%s", tt.name, size, ansi.Strip(box))
			}
		}
	}
}

// A QR code shows whole or not at all.
func TestQRCodeNeverCut(t *testing.T) {
	code := strings.Split(qrBlock(testQR), "\n")
	m := testModel(t)
	m.e2ee.verify = &verifyState{VerifyMsg: matrix.VerifyMsg{Step: matrix.VerifyReady, SAS: true, QR: testQR}, showQR: true}
	shown := 0
	const tallest = 50
	for height := minHeight; height <= tallest; height++ {
		m = resize(m, 80, height)
		styled := m.e2eePopup()
		box := ansi.Strip(styled)
		rows := strings.Count(box, ansi.Strip(code[0]))
		switch {
		case rows == len(code):
			shown++
			for i, line := range code { // The colors are the code
				if !strings.Contains(styled, line) {
					t.Fatalf("height %d: row %d changed", height, i)
				}
			}
		case rows != 0 || !strings.Contains(box, "too small for the QR"):
			t.Fatalf("height %d: %d of %d rows:\n%s", height, rows, len(code), box)
		}
	}
	if shown == 0 || shown > tallest-minHeight {
		t.Errorf("code shown at %d heights", shown)
	}
}

func TestWarningsShowOneByOne(t *testing.T) {
	m := testModel(t)
	for _, text := range []string{"first", "second"} {
		m = feed(m, matrix.IdentityWarningMsg{Text: text})
	}
	m, _ = press(t, m, "ctrl+v")
	for _, text := range []string{"first", "second"} {
		if !strings.Contains(ansi.Strip(m.e2eePopup()), text) {
			t.Errorf("%s warning not shown", text)
		}
		m, _ = press(t, m, "enter")
	}
	if m.e2ee.popup != popupNone {
		t.Error("popup still open")
	}
}
