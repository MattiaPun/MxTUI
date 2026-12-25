package ui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
)

// loginView draws the login box. The keys always show: a long error or
// address is cut to the lines left over.
func loginView(m model) string {
	width := min(popupText, m.width-loginBoxStyle.GetHorizontalFrameSize())
	head := loginHeaderStyle.Render("Welcome to MxTUI") // With a blank line
	hints := []string{"[tab] Next field", "[ctrl+t] Login method", "[enter] Log in"}
	if m.browser != nil {
		hints = []string{"[esc] Cancel"}
	}
	footer := []string{""}
	for _, l := range flow(hints, width) {
		footer = append(footer, subtleStyle.Render(l))
	}
	room := m.height - loginBoxStyle.GetVerticalFrameSize() - lipgloss.Height(head) - len(footer)

	var body []string
	if m.browser != nil {
		body = append(wrap("Open this page in a browser and approve MxTUI:", width), "")
		tail := []string{"", subtleStyle.Render("Waiting for approval...")}
		if code := matrix.OneLine(m.browser.Code()); code != "" {
			tail = append([]string{"", "Code: " + boldStyle.Render(code)}, tail...)
		}
		url := matrix.OneLine(m.browser.URL())
		link := wrap(highlightStyle.Hyperlink(url).Render(url), width)
		body = append(body, clip(link, max(room-len(body)-len(tail), 1))...)
		body = append(body, tail...)
	} else {
		method := map[int]string{
			loginPassword: "Password", loginOAuth: "OAuth / device code", loginSSO: "SSO / browser",
		}[m.loginType]
		body = []string{highlightStyle.Bold(true).Render("Login method: < " + method + " >"), ""}
		for _, in := range m.loginInputs[:m.loginFields()] {
			body = append(body, in.View())
		}
		if m.loading {
			body = append(body, "", subtleStyle.Render("Connecting..."))
		}
		if m.loginErr != "" {
			failed := wrap(errorStyle.Render(matrix.OneLine(m.loginErr)), width)
			body = append(body, "")
			body = append(body, clip(failed, max(room-len(body), 1))...)
		}
	}

	// One left aligned block, so the fields stay in a column
	content := lipgloss.JoinVertical(lipgloss.Center, append([]string{head,
		lipgloss.NewStyle().Align(lipgloss.Left).Render(strings.Join(body, "\n"))}, footer...)...)
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, loginBoxStyle.Render(content))
}
