package ui

import (
	"github.com/charmbracelet/lipgloss"
)

func loginView(m model) string {
	authStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("212")).Bold(true)

	var body string
	help := "[TAB] Next Field   [Ctrl+t] Change Auth   [ENTER] Login"

	switch {
	case m.browser != nil:
		lines := []string{"Open this page in a browser and approve MxTUI:", "", highlightStyle.Render(m.browser.URL()), ""}
		if code := m.browser.Code(); code != "" {
			lines = append(lines, "Code: "+lipgloss.NewStyle().Bold(true).Render(code), "")
		}
		body = lipgloss.JoinVertical(lipgloss.Center, append(lines, subtleStyle.Render("Waiting for approval..."))...)
		help = "[ESC] Cancel"

	default:
		method := "Auth Method: < Password >"
		fields := []string{m.loginInputs[inputHomeserver].View(), m.loginInputs[inputUser].View(), m.loginInputs[inputPassword].View()}
		switch m.loginType {
		case loginOAuth:
			method = "Auth Method: < OAuth / device code >"
			fields = fields[:2]
		case loginSSO:
			method = "Auth Method: < SSO / browser >"
			fields = fields[:2]
		}
		body = lipgloss.JoinVertical(lipgloss.Left,
			authStyle.Render(method),
			"",
			lipgloss.JoinVertical(lipgloss.Left, fields...),
		)
		if m.loading {
			body = lipgloss.JoinVertical(lipgloss.Left, body, "", subtleStyle.Render("Connecting..."))
		}
	}

	errorDisplay := ""
	if m.loginErr != "" {
		errorDisplay = errorStyle.Width(60).Render(m.loginErr)
	}

	content := lipgloss.JoinVertical(lipgloss.Center,
		loginHeaderStyle.Render("Welcome to MxTUI"),
		"",
		body,
		"",
		errorDisplay,
		loginHelpStyle.Render(help),
	)

	return lipgloss.Place(
		m.width,
		m.height,
		lipgloss.Center,
		lipgloss.Center,
		loginBoxStyle.Render(content),
		lipgloss.WithWhitespaceChars(" "),
		lipgloss.WithWhitespaceForeground(lipgloss.NoColor{}),
	)
}
