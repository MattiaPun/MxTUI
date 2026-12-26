package ui

import (
	"bufio"
	"context"
	"log"
	"os/exec"
	"runtime"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"git.punjwani.pm/Mattia/MxTUI/internal/config"
	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
)

// notification is what a desktop notification shows.
type notification struct {
	title  string
	sender string // Who wrote the body, empty when the title says so
	body   string
	icon   func() string // Loads a picture and returns its path, may be nil
	click  func()        // Runs in the background on a click, may be nil. Not on macOS
}

// notifyCmd shows a desktop notification when desktop_notifications is on.
// It uses notify-send, or osascript on macOS; without them it does nothing.
func notifyCmd(n notification) tea.Cmd {
	if !config.AppConfig.App.Notifications {
		return nil
	}
	return func() tea.Msg {
		if runtime.GOOS == "darwin" {
			// Text as arguments, never inside the script
			_ = exec.Command("osascript",
				"-e", "on run argv",
				"-e", "display notification (item 3 of argv) with title (item 1 of argv) subtitle (item 2 of argv)",
				"-e", "end run", notOption(n.title), notOption(n.sender), notOption(n.body)).Run()
			return nil
		}
		args := []string{"--app-name=MxTUI", "--category=im.received"}
		if n.icon != nil {
			if path := n.icon(); path != "" {
				args = append(args, "--icon="+path)
			}
		}
		// Notification servers read markup in the body, not in the title
		body := markupEscaper.Replace(n.body)
		if n.sender != "" {
			body = "<b>" + markupEscaper.Replace(n.sender) + "</b>\n" + body
		}
		if n.click != nil {
			args = append(args, "--print-id", "--action=default=Open")
		}
		cmd := exec.Command("notify-send", append(args, notOption(n.title), notOption(body))...)
		if n.click == nil {
			_ = cmd.Run()
			return nil
		}
		// With an action notify-send runs until the notification closes. It
		// prints the ID once the notification shows, and the action on a click.
		stdout, err := cmd.StdoutPipe()
		if err != nil || cmd.Start() != nil {
			return nil
		}
		lines := bufio.NewScanner(stdout)
		lines.Scan()
		go func() {
			if lines.Scan() && lines.Text() == "default" {
				n.click()
			}
			_ = cmd.Wait()
		}()
		return nil
	}
}

// avatarIcon loads the avatar for a notification, which does not wait long
// for it. Nil without one.
func avatarIcon(client *matrix.Client, url string) func() string {
	if client == nil || url == "" || !config.AppConfig.Theme.DisplayAvatars {
		return nil
	}
	return func() string {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		path, err := client.AvatarFile(ctx, url)
		if err != nil {
			log.Printf("[MEDIA] Notification avatar: %v", err)
		}
		return path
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
