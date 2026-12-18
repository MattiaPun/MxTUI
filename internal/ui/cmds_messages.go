package ui

import (
	"context"
	"fmt"
	"os"

	"github.com/MattiaPun/MxTUI/internal/matrix"
	"github.com/atotto/clipboard"
	"github.com/aymanbagabas/go-osc52/v2"
	tea "github.com/charmbracelet/bubbletea"
)

// action runs one request and reports its outcome as an actionResultMsg.
func action(ok string, fn func(ctx context.Context) error) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		if err := fn(ctx); err != nil {
			return actionResultMsg{err: err}
		}
		return actionResultMsg{status: ok}
	}
}

// sendCmd sends a draft. On failure the result carries the composer text,
// so it can be put back.
func sendCmd(client *matrix.Client, roomID string, d matrix.Draft, text string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		if err := client.Send(ctx, roomID, d); err != nil {
			return actionResultMsg{err: err, room: roomID, unsent: text}
		}
		return actionResultMsg{}
	}
}

func reactCmd(client *matrix.Client, roomID, eventID, key string) tea.Cmd {
	return action("", func(ctx context.Context) error { return client.React(ctx, roomID, eventID, key) })
}

func redactCmd(client *matrix.Client, roomID, eventID string) tea.Cmd {
	return action("", func(ctx context.Context) error { return client.Redact(ctx, roomID, eventID) })
}

func markReadCmd(client *matrix.Client, roomID, eventID string) tea.Cmd {
	return action("", func(ctx context.Context) error { return client.MarkRead(ctx, roomID, eventID) })
}

func typingCmd(client *matrix.Client, roomID string, typing bool) tea.Cmd {
	return action("", func(ctx context.Context) error { return client.Typing(ctx, roomID, typing) })
}

func joinCmd(client *matrix.Client, room string) tea.Cmd {
	return action("joined "+room, func(ctx context.Context) error {
		_, err := client.Join(ctx, room)
		return err
	})
}

func leaveCmd(client *matrix.Client, roomID string) tea.Cmd {
	return action("left the room", func(ctx context.Context) error { return client.Leave(ctx, roomID) })
}

func inviteCmd(client *matrix.Client, roomID, userID string) tea.Cmd {
	return action("invited "+userID, func(ctx context.Context) error { return client.Invite(ctx, roomID, userID) })
}

func nickCmd(client *matrix.Client, name string) tea.Cmd {
	return action("display name set to "+name, func(ctx context.Context) error { return client.SetNick(ctx, name) })
}

func topicCmd(client *matrix.Client, roomID, topic string) tea.Cmd {
	return action("topic changed", func(ctx context.Context) error { return client.SetTopic(ctx, roomID, topic) })
}

func dmCmd(client *matrix.Client, userID string) tea.Cmd {
	return action("started a chat with "+userID, func(ctx context.Context) error {
		_, err := client.CreateDM(ctx, userID)
		return err
	})
}

// copyCmd puts text on the clipboard. Without a system clipboard tool
// (xclip, xsel, wl-copy) it asks the terminal through OSC 52.
func copyCmd(text, what string) tea.Cmd {
	return func() tea.Msg {
		if err := clipboard.WriteAll(text); err != nil {
			if _, err := osc52.New(text).WriteTo(os.Stdout); err != nil {
				return actionResultMsg{err: fmt.Errorf("copy failed: %w", err)}
			}
		}
		return actionResultMsg{status: "copied " + what}
	}
}
