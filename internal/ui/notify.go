package ui

import (
	"os/exec"
	"runtime"

	"github.com/MattiaPun/MxTUI/internal/config"
	tea "github.com/charmbracelet/bubbletea"
)

// notifyCmd shows a desktop notification when desktop_notifications is on.
// It uses notify-send, or osascript on macOS; without them it does nothing.
func notifyCmd(title, body string) tea.Cmd {
	if !config.AppConfig.App.Notifications {
		return nil
	}
	return func() tea.Msg {
		cmd := exec.Command("notify-send", "--app-name=MxTUI", title, body)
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
