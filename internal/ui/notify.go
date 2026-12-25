package ui

import (
	"os/exec"
	"runtime"
	"strings"

	"github.com/MattiaPun/MxTUI/internal/config"
	tea "github.com/charmbracelet/bubbletea"
)

// notifyCmd shows a desktop notification when desktop_notifications is on.
// It uses notify-send, or osascript on macOS; without them it does nothing.
func notifyCmd(title, body string) tea.Cmd {
	if !config.AppConfig.App.Notifications {
		return nil
	}
	title, body = notOption(title), notOption(body)
	return func() tea.Msg {
		// Notification servers read markup in the body, not in the title
		cmd := exec.Command("notify-send", "--app-name=MxTUI", title, markupEscaper.Replace(body))
		if runtime.GOOS == "darwin" {
			// Text as arguments, never inside the script
			cmd = exec.Command("osascript",
				"-e", "on run argv",
				"-e", "display notification (item 2 of argv) with title (item 1 of argv)",
				"-e", "end run", title, body)
		}
		_ = cmd.Run()
		return nil
	}
}

var markupEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// notOption keeps text of others from being read as an option.
func notOption(s string) string {
	if strings.HasPrefix(s, "-") {
		return " " + s
	}
	return s
}
