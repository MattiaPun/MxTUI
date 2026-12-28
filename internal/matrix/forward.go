package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/html"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/format"
	"maunium.net/go/mautrix/id"
)

// Forward sends a copy of a message to another room, in its newest version.
func (c *Client) Forward(ctx context.Context, fromRoom, eventID, toRoom string) error {
	c.mu.Lock()
	var msg Message // A copy: sync changes the original
	var sender string
	if r := c.rooms[id.RoomID(fromRoom)]; r != nil {
		if found := r.find(eventID); found != nil {
			msg, sender = *found, r.displayName(id.UserID(found.Sender))
		}
	}
	c.mu.Unlock()
	evtType, content, err := forwardContent(&msg)
	if err != nil {
		return err
	}
	unpill(content)
	// The action of somebody else must not become ours
	if content.MsgType == event.MsgEmote && msg.Sender != c.cli.UserID.String() {
		content.MsgType, content.Body = event.MsgText, "* "+sender+" "+content.Body
		if content.FormattedBody != "" {
			content.FormattedBody = "* " + html.EscapeString(sender) + " " + content.FormattedBody
		}
	}

	rid := id.RoomID(toRoom)
	txn := c.NewTxn()
	req, err := c.sendRequest(rid, txn)
	if err != nil {
		return err
	}
	echo := Message{ID: txn, Sender: c.cli.UserID.String(), Time: time.Now(), Pending: true}
	fillContent(&echo, content)
	if evtType == event.EventSticker {
		echo.setMedia("sticker", content)
	}
	return c.sendEchoed(ctx, rid, evtType, content, echo, req)
}

// forwardContent builds the event to send from what we show, field by field,
// so no reply, thread, mention or edit data of the original comes along. An
// attachment keeps its address: with File set it stays encrypted on the
// server, and whoever reads the event gets the key.
func forwardContent(msg *Message) (event.Type, *event.MessageEventContent, error) {
	content := &event.MessageEventContent{
		Body:     msg.Body,
		Mentions: &event.Mentions{}, // Empty, or old push rules search the text
	}
	if msg.HTML != "" {
		content.Format, content.FormattedBody = event.FormatHTML, event.TrimReplyFallbackHTML(msg.HTML)
	}
	switch {
	case msg.ID == "":
		return event.Type{}, nil, errors.New("the message is not loaded anymore")
	case msg.Pending:
		return event.Type{}, nil, errors.New("the message is not sent yet")
	}
	switch msg.Kind {
	case KindText:
		content.MsgType = event.MsgText
	case KindNotice:
		content.MsgType = event.MsgNotice
	case KindEmote:
		content.MsgType = event.MsgEmote
	case KindMedia:
		return forwardMedia(content, msg.Media)
	default:
		return event.Type{}, nil, errors.New("this message cannot be forwarded")
	}
	return event.EventMessage, content, nil
}

// unpill turns mentions of users into their text, so no user ID travels with
// the copy. The plain body of a markdown message repeats the link, in any
// spelling: it is written anew from what is left.
func unpill(content *event.MessageEventContent) {
	var out strings.Builder
	var mention, found bool
	z := html.NewTokenizer(strings.NewReader(content.FormattedBody))
	for z.Next() != html.ErrorToken {
		raw := string(z.Raw()) // Token changes the buffer
		switch t := z.Token(); {
		case t.Data == "a" && t.Type == html.StartTagToken && slices.ContainsFunc(t.Attr, isUserLink):
			mention, found = true, true
			continue
		case t.Data == "a" && t.Type == html.EndTagToken && mention:
			mention = false
			continue
		}
		out.WriteString(raw)
	}
	if found {
		content.FormattedBody = out.String()
		// Without pills: they would drop the labels of room and event links
		parser := *format.MarkdownHTMLParser
		parser.PillConverter = nil
		content.Body, _ = format.HTMLToMarkdownFull(&parser, content.FormattedBody)
	}
}

// isUserLink reports an href that names a user. Not the parser of mautrix: it
// gives up on a user ID with a "/", which is allowed.
func isUserLink(a html.Attribute) bool {
	u, err := url.Parse(strings.TrimSpace(a.Val))
	switch {
	case a.Key != "href" || err != nil:
		return false
	case u.Scheme == "matrix":
		return strings.HasPrefix(u.Opaque, "u/") || strings.HasPrefix(u.Opaque, "user/")
	}
	return strings.HasSuffix(strings.ToLower(u.Hostname()), "matrix.to") && strings.HasPrefix(u.Fragment, "/@")
}

func forwardMedia(content *event.MessageEventContent, media *Media) (event.Type, *event.MessageEventContent, error) {
	fail := func(err error) (event.Type, *event.MessageEventContent, error) { return event.Type{}, nil, err }
	if media == nil || media.URL == "" {
		return fail(errors.New("the file has no address"))
	}
	content.Body, content.FileName = media.Name, media.Name
	if media.Caption != "" {
		content.Body = media.Caption
	}
	content.Info = &event.FileInfo{
		MimeType: media.Mime, Size: int(media.Size), Width: media.Width, Height: media.Height,
		Duration: int(media.Duration / time.Millisecond),
	}
	if media.File == nil {
		content.URL = id.ContentURIString(media.URL)
	} else if err := json.Unmarshal(media.File, &content.File); err != nil {
		return fail(err)
	}
	if media.ThumbFile == nil {
		content.Info.ThumbnailURL = id.ContentURIString(media.Thumb)
	} else if err := json.Unmarshal(media.ThumbFile, &content.Info.ThumbnailFile); err != nil {
		return fail(err)
	}
	if media.Type == "sticker" {
		return event.EventSticker, content, nil
	}
	content.MsgType = event.MessageType("m." + media.Type)
	return event.EventMessage, content, nil
}
