package ui

import (
	"fmt"
	"image/color"
	"strings"
	"time"

	"github.com/MattiaPun/MxTUI/internal/format"
	"github.com/MattiaPun/MxTUI/internal/matrix"
	"github.com/boombuler/barcode/qr"
	"github.com/charmbracelet/lipgloss"
)

// e2eePopup renders the open E2EE popup, or "" when there is none.
func (m model) e2eePopup() string {
	s := m.e2ee
	if s.verify != nil {
		return popupStyle.Render(m.verifyView())
	}
	title := lipgloss.NewStyle().Bold(true)
	var lines []string
	switch s.popup {
	case popupNone:
		return ""

	case popupSecurity:
		lines = m.securityView()

	case popupRecovery:
		lines = []string{title.Render("Recovery key"), "",
			"Enter your recovery key or passphrase to verify this session",
			"and restore your message keys from the key backup.", "",
			s.input.View()}

	case popupPassword:
		what := "Your account password is needed to set up encryption."
		switch s.pwFor {
		case pwReset:
			what = "This replaces your recovery key and key backup. Other users\nmust verify you again. Enter your account password (empty if\nthe server does not ask for one)."
		case pwSignOut:
			what = "Enter your account password to sign out " + s.target + "."
		}
		lines = []string{title.Render("Account password"), "", what, "", s.input.View()}

	case popupKey:
		lines = []string{title.Render("Your recovery key"), "",
			"Write it down and keep it safe. It unlocks your encrypted",
			"messages on new sessions. MxTUI shows it only this once.", "",
			highlightStyle.Bold(true).Render(s.key), ""}
		if s.copied != "" {
			lines = append(lines, subtleStyle.Render(s.copied), "")
		}
		lines = append(lines, subtleStyle.Render("[c] Copy   [enter] I saved it"))
		return popupStyle.Render(strings.Join(lines, "\n"))

	case popupDevices:
		lines = m.devicesView()

	case popupRename:
		lines = []string{title.Render("Rename session " + s.target), "", s.input.View()}

	case popupVerifyWho:
		lines = []string{title.Render("Verify a user"), "",
			"Compare emoji with them, in person or on a call.", "", s.input.View()}

	case popupApprove:
		what := "Your server wants you to approve the reset in the browser."
		if s.pwFor == pwSignOut {
			what = "Sign out " + s.target + " on your account page in the browser."
		}
		lines = []string{title.Render("Approve in the browser"), "", what,
			"If it did not open, go to:", "", highlightStyle.Render(s.url), ""}
		if s.copied != "" {
			lines = append(lines, subtleStyle.Render(s.copied), "")
		}
		if s.err != "" {
			lines = append(lines, errorStyle.Render(s.err), "")
		}
		hint := "[enter] Done   [o] Open   [c] Copy link   [esc] Cancel"
		if s.busy {
			hint = "Working..."
		}
		return popupStyle.Render(strings.Join(append(lines, subtleStyle.Render(hint)), "\n"))

	case popupReset:
		lines = []string{warningStyle.Bold(true).Render("Reset encryption?"), "",
			"This makes a new recovery key and key backup. Your old",
			"recovery key stops working, and other users must verify",
			"you again.", ""}
		if s.err != "" {
			lines = append(lines, errorStyle.Render(s.err), "")
		}
		hint := "[y] Reset   [n] Cancel"
		if s.busy {
			hint = "Working..."
		}
		lines = append(lines, subtleStyle.Render(hint))
		return popupStyle.Render(strings.Join(lines, "\n"))

	case popupWarnings:
		lines = []string{warningStyle.Bold(true).Render("Encryption warning"), ""}
		for _, w := range s.warnings {
			lines = append(lines, warningStyle.Render("! ")+w)
		}
		lines = append(lines, "", subtleStyle.Render("[enter] I understand"))
		return popupStyle.Render(strings.Join(lines, "\n"))
	}

	if s.err != "" {
		lines = append(lines, "", errorStyle.Render(s.err))
	}
	switch {
	case s.busy:
		lines = append(lines, "", subtleStyle.Render("Working..."))
	case s.popup == popupDevices:
		lines = append(lines, "", subtleStyle.Render("[v] Verify   [r] Rename   [x] Sign out   [esc] Close"))
	case s.popup != popupSecurity:
		lines = append(lines, "", subtleStyle.Render("[enter] OK   [esc] Cancel"))
	}
	return popupStyle.Render(strings.Join(lines, "\n"))
}

func (m model) securityView() []string {
	st := m.e2ee.status
	title := "Encryption"
	if st.CrossSigning && !st.Verified {
		title = "Verify this session"
	}
	yes := func(ok bool, good, bad string) string {
		if ok {
			return specialStyle.Render(good)
		}
		return warningStyle.Render(bad)
	}
	lines := []string{lipgloss.NewStyle().Bold(true).Render(title), ""}
	if !st.Ready {
		return append(lines, subtleStyle.Render("Encryption is starting..."), "", subtleStyle.Render("[esc] Close"))
	}
	backup := "off"
	if st.Backup != "" {
		backup = "on (version " + st.Backup + ")"
	}
	lines = append(lines,
		"This session:  "+yes(st.Verified, "verified", "not verified"),
		"Cross-signing: "+yes(st.CrossSigning, "set up", "not set up"),
		"Key backup:    "+yes(st.Backup != "", backup, backup),
	)
	if st.Err != "" {
		lines = append(lines, "", errorStyle.Render(st.Err))
	}
	if st.CrossSigning && !st.Verified {
		lines = append(lines, "",
			"Other sessions cannot trust this one yet, and old messages",
			"stay locked. Verify it:")
	}
	closeHint := "[esc] Close"
	if !st.Verified {
		closeHint = "[esc] Skip"
	}
	lines = append(lines, "",
		"[v] Verify with another session",
		"[r] Enter recovery key or passphrase",
		"[u] Verify a user",
		"[d] Sessions",
		"[n] New recovery key (reset)",
		"",
		subtleStyle.Render(closeHint),
	)
	return lines
}

func (m model) devicesView() []string {
	s := m.e2ee
	lines := []string{lipgloss.NewStyle().Bold(true).Render("Sessions"), ""}
	if s.devices == nil {
		return append(lines, subtleStyle.Render("Loading..."))
	}
	for i, d := range s.devices {
		cursor := "  "
		if i == s.devIdx {
			cursor = cursorFocusedStyle.Render("> ")
		}
		mark := warningStyle.Render("unverified")
		if d.Verified {
			mark = specialStyle.Render("verified  ")
		}
		name := matrix.OneLine(d.Name)
		if name == "" {
			name = d.ID
		}
		if d.Current {
			name += " (this session)"
		}
		seen := ""
		if !d.LastSeen.IsZero() {
			seen = subtleStyle.Render(" · " + d.LastSeen.Format(time.DateTime))
		}
		lines = append(lines, cursor+mark+"  "+lipgloss.NewStyle().Width(32).MaxWidth(32).Render(name)+" "+subtleStyle.Render(d.ID)+seen)
	}
	return lines
}

func (m model) verifyView() string {
	v := m.e2ee.verify
	title := lipgloss.NewStyle().Bold(true)
	self := v.user == "" || (m.client != nil && v.user == m.client.UserID())
	who := v.user
	if self {
		who = "your other session"
		if v.device != "" {
			who += " " + v.device
		}
	}

	var lines []string
	switch v.Step {
	case matrix.VerifyRequested:
		what := who + " wants to verify you."
		if self {
			what = "Your session " + v.device + " wants to verify this one."
		}
		lines = []string{title.Render("Verification request"), "", what, "",
			subtleStyle.Render("[y] Accept   [n] Decline")}

	case matrix.VerifyWaiting:
		lines = []string{title.Render("Verification"), "",
			"Waiting for " + who + " to accept...", "",
			subtleStyle.Render("[esc] Cancel")}

	case matrix.VerifyReady:
		lines = []string{title.Render("Verify " + who), ""}
		if v.showQR && v.QR != nil {
			lines = append(lines, "Scan this code with the other device:", "", qrBlock(v.QR), "",
				subtleStyle.Render("Waiting for the scan...   [c] Hide code"))
		} else {
			if v.SAS {
				lines = append(lines, "[s] Compare emoji")
			}
			if v.QR != nil {
				lines = append(lines, "[c] Show a QR code for the other device to scan")
			}
			if !v.SAS && v.QR == nil {
				lines = append(lines, warningStyle.Render("The other device offers no method MxTUI supports."))
			}
		}
		lines = append(lines, "", subtleStyle.Render("[esc] Cancel"))

	case matrix.VerifySAS:
		lines = []string{title.Render("Compare with " + who), "",
			"Confirm the same appears on both screens, in this order:", "", sasView(v.Emojis, v.Decimals), ""}
		if v.confirmed {
			lines = append(lines, subtleStyle.Render("Waiting for the other side to confirm..."))
		} else {
			lines = append(lines, subtleStyle.Render("[y] They match   [n] They don't match   [esc] Cancel"))
		}

	case matrix.VerifyScanned:
		lines = []string{title.Render("Code scanned"), "",
			"Does the other device show that the verification worked?", "",
			subtleStyle.Render("[y] Yes   [n] No")}

	case matrix.VerifyDone:
		what := v.user + " is verified."
		if self {
			what = "This session and " + who + " trust each other now."
		}
		lines = []string{specialStyle.Bold(true).Render("Verified"), "", what, "", subtleStyle.Render("[enter] Close")}

	case matrix.VerifyCancelled:
		lines = []string{warningStyle.Bold(true).Render("Verification ended"), "", matrix.OneLine(v.Reason), "", subtleStyle.Render("[enter] Close")}
	}
	return strings.Join(lines, "\n")
}

// sasView lays out the 7 emoji with their names under them; terminals do
// not draw every emoji, the names are what people compare. Numbers when
// the other side offers no emoji.
func sasView(emojis []matrix.SASEmoji, decimals []int) string {
	if len(emojis) == 0 {
		nums := make([]string, len(decimals))
		for i, d := range decimals {
			nums[i] = fmt.Sprintf("%04d", d)
		}
		return highlightStyle.Bold(true).Render(strings.Join(nums, "  "))
	}
	cells := make([]string, len(emojis))
	for i, e := range emojis {
		cells[i] = lipgloss.NewStyle().Width(11).Align(lipgloss.Center).Render(e.Emoji + "\n" + highlightStyle.Render(e.Name))
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, cells...)
}

// qrBlock draws a QR code with half blocks: one text row holds two module
// rows. Colors are explicit black on white, so a dark terminal theme does
// not invert the code.
func qrBlock(data []byte) string {
	code, err := qr.Encode(string(data), qr.L, qr.Unicode)
	if err != nil {
		return errorStyle.Render("QR code: " + err.Error())
	}
	const quiet = 2
	size := code.Bounds().Dx()
	dark := func(x, y int) bool {
		x, y = x-quiet, y-quiet
		if x < 0 || y < 0 || x >= size || y >= size {
			return false
		}
		return code.At(x, y) == color.Black
	}
	shade := func(d bool) string {
		if d {
			return "16" // Black in the 256 color cube
		}
		return "231" // White
	}
	var b strings.Builder
	total := size + 2*quiet
	for y := 0; y < total; y += 2 {
		for x := range total {
			fmt.Fprintf(&b, "\x1b[38;5;%sm\x1b[48;5;%sm▀", shade(dark(x, y)), shade(dark(x, y+1)))
		}
		b.WriteString("\x1b[0m")
		if y+2 < total {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// trustLabel is the room header's encryption marker.
func (m model) trustLabel(roomID string) string {
	switch m.e2ee.roomTrust[roomID] {
	case matrix.TrustVerified:
		return specialStyle.Render("E2E verified")
	case matrix.TrustUnverified:
		return warningStyle.Render("E2E unverified sessions")
	}
	return specialStyle.Render("E2E")
}

// shieldMark is the per-message encryption marker.
func shieldMark(s matrix.Shield) format.Span {
	switch s {
	case matrix.ShieldVerified:
		return format.Span{Text: " ✓", Style: specialStyle}
	case matrix.ShieldUnverified:
		return format.Span{Text: " ⚠ unverified device", Style: warningStyle}
	case matrix.ShieldUnencrypted:
		return format.Span{Text: " ⚠ not encrypted", Style: warningStyle}
	}
	return format.Span{}
}
