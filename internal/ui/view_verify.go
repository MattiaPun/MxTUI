package ui

import (
	"cmp"
	"fmt"
	"image/color"
	"slices"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"git.punjwani.pm/Mattia/MxTUI/internal/format"
	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
	"github.com/boombuler/barcode/qr"
	"github.com/charmbracelet/x/ansi"
)

const (
	devicesWidth = 96 // Widest device list
	sasCell      = 11 // One emoji with its name
)

// e2eePopup renders the open E2EE popup, or "" when there is none.
func (m model) e2eePopup() string {
	s := m.e2ee
	if s.verifying() {
		return m.verifyPopup()
	}
	target := matrix.OneLine(s.target)
	var title string
	var body []string
	hints := []string{"[enter] OK", "[esc] Cancel"}

	switch s.popup {
	case popupNone:
		return ""

	case popupSecurity:
		return m.securityPopup()

	case popupDevices:
		return m.devicesPopup()

	case popupRecovery:
		title = "Recovery key"
		body = []string{"Enter your recovery key or passphrase to verify this session and restore your message keys from the key backup.", "", s.input.View()}

	case popupPassword:
		title = "Account password"
		what := "Your account password is needed to set up encryption."
		switch s.pwFor {
		case pwReset:
			what = "This replaces your recovery key and key backup. Other users must verify you again. Enter your account password (empty if the server does not ask for one)."
		case pwSignOut:
			what = "Enter your account password to sign out " + target + "."
		}
		body = []string{what, "", s.input.View()}

	case popupKey:
		title = "Your recovery key"
		body = []string{"Write it down and keep it safe. It unlocks your encrypted messages on new sessions. MxTUI shows it only this once.", "",
			highlightStyle.Bold(true).Render(s.key)}
		if s.copied != "" {
			body = append(body, "", subtleStyle.Render(s.copied))
		}
		hints = []string{"[c] Copy", "[enter] I saved it"}

	case popupRename:
		title = "Rename session " + target
		body = []string{s.input.View()}

	case popupVerifyWho:
		title = "Verify a user"
		body = []string{"Compare emoji with them, in person or on a call.", "", s.input.View()}

	case popupKeyFile, popupKeyPass, popupKeyAgain:
		title = "Import room keys"
		what := "Read the message keys that this or another Matrix client saved in a file."
		if s.export {
			title = "Export room keys"
			what = "Save the keys of your encrypted messages in a new file, for another Matrix client or as a copy."
		}
		switch {
		case s.popup == popupKeyFile:
			hints = []string{"[enter] Next", "[tab] Complete", "[esc] Cancel"}
		case s.popup == popupKeyAgain:
			what = "Enter the passphrase again."
		case s.export:
			what = "Choose a passphrase. Whoever has it and the file can read your messages."
			hints[0] = "[enter] Next"
		default:
			what = "Enter the passphrase of the file."
		}
		body = []string{what, "", s.input.View()}

	case popupApprove:
		title = "Approve in the browser"
		what := "Your server wants you to approve the reset in the browser."
		if s.pwFor == pwSignOut {
			what = "Sign out " + target + " on your account page in the browser."
		}
		body = []string{what}
		if s.copied != "" {
			body = append(body, "", subtleStyle.Render(s.copied))
		}
		body = append(body, m.errorBlock(s.err)...)
		// Last: a very long address may be cut, and can still be copied
		body = append(body, "", "If it did not open, go to:", highlightStyle.Render(matrix.OneLine(s.url)))
		hints = []string{"[enter] Done", "[o] Open", "[c] Copy link", "[esc] Cancel"}

	case popupReset:
		title = warningStyle.Render("Reset encryption?")
		body = []string{"This makes a new recovery key and key backup. Your old recovery key stops working, and other users must verify you again."}
		hints = []string{"[y] Reset", "[n] Cancel"}

	case popupWarnings:
		title = warningStyle.Render("Encryption warning")
		if len(s.warnings) > 0 { // One at a time, so none goes away unseen
			body = []string{matrix.OneLine(s.warnings[0])}
		}
		hints = []string{"[enter] I understand"}
		if more := len(s.warnings) - 1; more > 0 {
			hints = append(hints, fmt.Sprintf("%d more", more))
		}
		return m.popup(popupText, boldStyle.Render(title), body, hints...)
	}

	if s.popup != popupApprove {
		body = append(body, m.errorBlock(s.err)...)
	}
	if s.busy {
		hints = []string{"Working..."}
	}
	return m.popup(popupText, boldStyle.Render(title), body, hints...)
}

// errorBlock is an error below a blank line, a few lines at most so that it
// does not push out the rest.
func (m model) errorBlock(text string) []string {
	if text == "" {
		return nil
	}
	width := m.popupWidth(popupText)
	lines := wrap(matrix.OneLine(text), width)
	out := []string{""}
	for _, l := range clip(lines, errorRows) {
		out = append(out, errorStyle.Render(strings.TrimRight(l, " ")))
	}
	return out
}

func (m model) securityPopup() string {
	st := m.e2ee.status
	title := "Encryption"
	if st.CrossSigning && !st.Verified {
		title = "Verify this session"
	}
	title = boldStyle.Render(title)
	if !st.Ready {
		return m.popup(popupText, title, []string{subtleStyle.Render("Encryption is starting...")}, "[esc] Close")
	}
	yes := func(ok bool, good, bad string) string {
		if ok {
			return specialStyle.Render(good)
		}
		return warningStyle.Render(bad)
	}
	backup := "off"
	if st.Backup != "" {
		backup = "on (version " + ansi.Truncate(matrix.OneLine(st.Backup), 12, "…") + ")"
	}
	body := []string{
		"This session:  " + yes(st.Verified, "verified", "not verified"),
		"Cross-signing: " + yes(st.CrossSigning, "set up", "not set up"),
		"Key backup:    " + yes(st.Backup != "", backup, backup),
	}
	body = append(body, m.errorBlock(st.Err)...)
	if st.CrossSigning && !st.Verified {
		body = append(body, "", "Other sessions do not trust this one yet, and old messages stay locked. Verify it:")
	}
	body = append(body, "",
		"[v] Verify with another session",
		"[r] Enter recovery key or passphrase",
		"[u] Verify a user  [d] Sessions", // Two in a row: with an error it just fits 24 lines
		"[n] New recovery key (reset)",
		"[e] Export room keys  [i] Import",
	)
	if !st.Verified {
		return m.popup(popupText, title, body, "[esc] Skip")
	}
	return m.popup(popupText, title, body, "[esc] Close")
}

func (m model) devicesPopup() string {
	s := m.e2ee
	title := boldStyle.Render("Sessions")
	hints := []string{"[v] Verify", "[r] Rename", "[x] Sign out", "[esc] Close"}
	if s.busy {
		hints = []string{"Working..."}
	}
	errLines := m.errorBlock(s.err)
	if s.devices == nil {
		text := "Loading..."
		if s.err != "" {
			text = "Could not load the sessions"
		}
		return m.popup(devicesWidth, title, append([]string{subtleStyle.Render(text)}, errLines...), hints...)
	}

	width := m.popupWidth(devicesWidth)
	rows := max(m.popupHeight()-3-len(flow(hints, width))-len(errLines), 1) // 3: title and two blank lines
	start := clamp(s.devIdx-rows/2, 0, len(s.devices)-rows)
	shown := s.devices[start:min(start+rows, len(s.devices))]

	idWidth, longest := 0, 0
	for _, d := range shown {
		idWidth = max(idWidth, lipgloss.Width(matrix.OneLine(d.ID)))
		longest = max(longest, lipgloss.Width(deviceName(d)+deviceSuffix(d, true)))
	}
	idWidth = min(idWidth, width/3)
	const markWidth, seenWidth = 10, len(time.DateTime) + 3
	nameWidth := width - 2 - markWidth - 2 - 1 - idWidth // Cursor, mark, gap, name, space, ID
	wide := nameWidth-seenWidth >= 24
	if wide {
		nameWidth -= seenWidth
	}
	nameWidth = max(min(nameWidth, longest), 1)

	var body []string
	for i, d := range shown {
		cursor := "  "
		if start+i == s.devIdx {
			cursor = cursorFocusedStyle.Render("> ")
		}
		mark := warningStyle.Render("unverified")
		if d.Verified {
			mark = specialStyle.Render("verified  ")
		}
		suffix := deviceSuffix(d, wide)
		name := ansi.Truncate(deviceName(d), max(nameWidth-lipgloss.Width(suffix), 1), "…") + suffix
		name += strings.Repeat(" ", max(nameWidth-lipgloss.Width(name), 0))
		line := cursor + mark + "  " + name + " " + subtleStyle.Render(ansi.Truncate(matrix.OneLine(d.ID), idWidth, "…"))
		if wide && !d.LastSeen.IsZero() {
			line += subtleStyle.Render(" · " + d.LastSeen.Format(time.DateTime))
		}
		body = append(body, line)
	}
	return m.popup(devicesWidth, title, append(body, errLines...), hints...)
}

func deviceName(d matrix.Device) string {
	return cmp.Or(matrix.OneLine(d.Name), matrix.OneLine(d.ID))
}

func deviceSuffix(d matrix.Device, wide bool) string {
	switch {
	case !d.Current:
		return ""
	case wide:
		return " (this session)"
	}
	return " (this)"
}

func (m model) verifyPopup() string {
	v := m.e2ee.verify
	self := v.user == "" || (m.client != nil && v.user == m.client.UserID())
	device := matrix.OneLine(v.device)
	who := matrix.OneLine(v.user)
	if self {
		who = strings.TrimSpace("your other session " + device)
	}

	title := "Verification"
	var body, hints []string
	switch v.Step {
	case matrix.VerifyRequested:
		title = "Verification request"
		body = []string{who + " wants to verify you."}
		if self {
			body = []string{"Your session " + device + " wants to verify this one."}
		}
		hints = []string{"[y] Accept", "[n] Decline"}

	case matrix.VerifyWaiting:
		body = []string{"Waiting for " + who + " to accept..."}
		hints = []string{"[esc] Cancel"}

	case matrix.VerifyReady:
		if v.showQR && v.QR != nil {
			return m.qrPopup(v.QR, v.SAS)
		}
		title = "Verify " + who
		if v.SAS {
			body = append(body, "[s] Compare emoji")
		}
		if v.QR != nil {
			body = append(body, "[c] Show a QR code for the other device to scan")
		}
		if len(body) == 0 {
			body = []string{warningStyle.Render("The other device offers no method MxTUI supports.")}
		}
		hints = []string{"[esc] Cancel"}

	case matrix.VerifySAS:
		want := max(popupText, sasCell*len(v.Emojis))
		body = []string{"Confirm the same appears on both screens, in this order:", "", sasView(v.Emojis, v.Decimals, m.popupWidth(want))}
		hints = []string{"[y] They match", "[n] They don't match", "[esc] Cancel"}
		if v.confirmed {
			hints = []string{"Waiting for the other side to confirm...", "[esc] Cancel"}
		}
		return m.popup(want, boldStyle.Render("Compare with "+who), body, hints...)

	case matrix.VerifyScanned:
		title = "Code scanned"
		body = []string{"Does the other device show that the verification worked?"}
		hints = []string{"[y] Yes", "[n] No"}

	case matrix.VerifyDone:
		title = specialStyle.Render("Verified")
		body = []string{who + " is verified."}
		if self {
			body = []string{"This session and " + who + " trust each other now."}
		}
		hints = []string{"[enter] Close"}

	case matrix.VerifyCancelled:
		title = warningStyle.Render("Verification ended")
		body = []string{matrix.OneLine(v.Reason)}
		hints = []string{"[enter] Close"}
	}
	return m.popup(popupText, boldStyle.Render(title), body, hints...)
}

// qrPopup shows the code only when all of it fits: no device can scan a part.
func (m model) qrPopup(data []byte, sas bool) string {
	title := boldStyle.Render("Scan with the other device")
	hints := []string{"Waiting for the scan...", "[c] Hide code", "[esc] Cancel"}
	code := qrBlock(data)
	width, height := lipgloss.Size(code)
	needW := width + popupStyle.GetHorizontalFrameSize()
	needH := height + 3 + len(flow(hints, width)) + popupStyle.GetVerticalFrameSize() // 3: title and two blank lines
	if m.width >= needW && m.height >= needH {
		return m.popup(width, title, []string{code}, hints...)
	}
	text := fmt.Sprintf("The terminal is too small for the QR code: it needs %dx%d, this one is %dx%d. Make it larger", needW, needH, m.width, m.height)
	if sas {
		text += ", or go back and compare emoji"
	}
	return m.popup(popupText, title, []string{warningStyle.Render(text + ".")}, "[c] Back", "[esc] Cancel")
}

// sasView lays out the 7 emoji with their names under them, in one row or in
// rows of 4 and 3; terminals do not draw every emoji, the names are what
// people compare. Numbers when the other side offers no emoji.
func sasView(emojis []matrix.SASEmoji, decimals []int, width int) string {
	if len(emojis) == 0 {
		nums := make([]string, len(decimals))
		for i, d := range decimals {
			nums[i] = fmt.Sprintf("%04d", d)
		}
		return highlightStyle.Bold(true).Render(strings.Join(nums, "  "))
	}
	perRow := len(emojis)
	if perRow*sasCell > width {
		perRow = 4
	}
	var rows []string
	for row := range slices.Chunk(emojis, perRow) {
		cells := make([]string, len(row))
		for i, e := range row {
			cells[i] = lipgloss.NewStyle().Width(sasCell).Align(lipgloss.Center).Render(e.Emoji + "\n" + highlightStyle.Render(e.Name))
		}
		rows = append(rows, lipgloss.JoinHorizontal(lipgloss.Top, cells...))
	}
	return strings.Join(rows, "\n\n")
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
