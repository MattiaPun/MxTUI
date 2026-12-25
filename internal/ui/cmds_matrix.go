package ui

import (
	"context"
	"os/exec"
	"runtime"
	"time"

	tea "charm.land/bubbletea/v2"
	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
)

const requestTimeout = 30 * time.Second

func loginPasswordCmd(homeserver, user, password string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		acc, err := matrix.LoginPassword(ctx, homeserver, user, password)
		return loginResultMsg{acc: acc, err: err}
	}
}

func startOAuthCmd(homeserver, user string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		login, err := matrix.StartOAuth(ctx, homeserver, user)
		if err != nil {
			return browserStartedMsg{err: err} // A nil *OAuthLogin in the interface is not nil
		}
		return browserStartedMsg{login: login}
	}
}

func startSSOCmd(homeserver, user string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		login, err := matrix.StartSSO(ctx, homeserver, user)
		if err != nil {
			return browserStartedMsg{err: err}
		}
		return browserStartedMsg{login: login}
	}
}

func waitBrowserCmd(ctx context.Context, login browserLogin) tea.Cmd {
	return func() tea.Msg {
		acc, err := login.Wait(ctx)
		return loginResultMsg{acc: acc, err: err, login: login}
	}
}

func paginateCmd(client *matrix.Client, roomID string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		more, err := client.Paginate(ctx, roomID)
		return paginateResultMsg{roomID: roomID, more: more, err: err}
	}
}

func logoutCmd(client *matrix.Client) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		return logoutResultMsg{err: client.Logout(ctx)}
	}
}

// openBrowser is best effort: the login box shows the URL as well.
func openBrowser(url string) tea.Cmd {
	return func() tea.Msg {
		name := "xdg-open"
		if runtime.GOOS == "darwin" {
			name = "open"
		}
		cmd := exec.Command(name, url)
		if cmd.Start() == nil {
			go func() { _ = cmd.Wait() }()
		}
		return nil
	}
}
