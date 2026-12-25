package ui

import (
	"context"

	tea "charm.land/bubbletea/v2"
	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
	"github.com/atotto/clipboard"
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

// sendCmd sends a message. On failure the result carries the draft it was,
// so it can be put back.
func sendCmd(client *matrix.Client, to place, d matrix.Draft, sent draft) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		if err := client.Send(ctx, to.room, d); err != nil {
			return actionResultMsg{err: err, to: to, unsent: &sent}
		}
		return actionResultMsg{}
	}
}

func reactCmd(client *matrix.Client, roomID, eventID, key string) tea.Cmd {
	return action("", func(ctx context.Context) error { return client.React(ctx, roomID, eventID, key) })
}

func redactCmd(client *matrix.Client, roomID, eventID string) tea.Cmd {
	return action("", func(ctx context.Context) error { return client.Redact(ctx, roomID, eventID, "") })
}

func markReadCmd(client *matrix.Client, roomID, eventID string) tea.Cmd {
	return func() tea.Msg {
		msg := action("", func(ctx context.Context) error { return client.MarkRead(ctx, roomID, eventID) })().(actionResultMsg)
		if msg.err != nil {
			msg.unread, msg.unreadID = roomID, eventID
		}
		return msg
	}
}

func typingCmd(client *matrix.Client, roomID string, typing bool) tea.Cmd {
	return action("", func(ctx context.Context) error { return client.Typing(ctx, roomID, typing) })
}

func joinCmd(client *matrix.Client, room string, via ...string) tea.Cmd {
	return roomCmd("joined "+room, func(ctx context.Context) (string, error) { return client.Join(ctx, room, via...) })
}

func leaveCmd(client *matrix.Client, roomID string) tea.Cmd {
	return action("left the room", func(ctx context.Context) error { return client.Leave(ctx, roomID) })
}

func inviteCmd(client *matrix.Client, roomID, userID string) tea.Cmd {
	return action("invited "+userID, func(ctx context.Context) error { return client.Invite(ctx, roomID, userID) })
}

func ignoreStatus(userID string, on bool) string {
	if on {
		return "ignoring " + userID
	}
	return "no longer ignoring " + userID
}

func ignoreCmd(client *matrix.Client, userID string, on bool) tea.Cmd {
	return action(ignoreStatus(userID, on), func(ctx context.Context) error { return client.SetIgnored(ctx, userID, on) })
}

func nickCmd(client *matrix.Client, name string) tea.Cmd {
	return action("display name set to "+name, func(ctx context.Context) error { return client.SetNick(ctx, name) })
}

func topicCmd(client *matrix.Client, roomID, topic string) tea.Cmd {
	return action("topic changed", func(ctx context.Context) error { return client.SetTopic(ctx, roomID, topic) })
}

func nameCmd(client *matrix.Client, roomID, name string) tea.Cmd {
	return action("room name changed", func(ctx context.Context) error { return client.SetName(ctx, roomID, name) })
}

func dmCmd(client *matrix.Client, userID string) tea.Cmd {
	return roomCmd("chat with "+userID, func(ctx context.Context) (string, error) { return client.CreateDM(ctx, userID) })
}

// copyCmd puts text on the clipboard. Without a system clipboard tool
// (xclip, xsel, wl-copy) it asks the terminal through OSC 52.
func copyCmd(text, what string) tea.Cmd {
	return func() tea.Msg {
		done := func() tea.Msg { return actionResultMsg{status: "copied " + what} }
		if err := clipboard.WriteAll(text); err != nil {
			return tea.BatchMsg{tea.SetClipboard(text), done}
		}
		return done()
	}
}
