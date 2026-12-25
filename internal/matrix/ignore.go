package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// Ignored users (m.ignored_user_list). Servers should leave out their
// messages, but not all of them do, and the buffer has older ones: they are
// hidden here.

// ignoredList keeps what other clients store with each user.
type ignoredList struct {
	Users map[id.UserID]json.RawMessage `json:"ignored_users"`
}

var errIgnored = errors.New("this message is from a user you ignore")

// hides reports whether a message is from an ignored user. State lines stay:
// they tell what happened to the room. Caller holds c.mu.
func (c *Client) hides(m *Message) bool {
	return m.Kind != KindState && c.ignored[id.UserID(m.Sender)]
}

// applyIgnored replaces the list. When someone left it the history loads
// anew: the server did not send what they wrote meanwhile. Caller holds c.mu.
func (c *Client) applyIgnored(list ignoredList) {
	next := make(map[id.UserID]bool, len(list.Users))
	for user := range list.Users {
		next[user] = true
	}
	if maps.Equal(next, c.ignored) {
		return
	}
	freed := false
	for user := range c.ignored {
		freed = freed || !next[user]
	}
	c.ignored = next
	for roomID, r := range c.rooms {
		c.changed[roomID.String()] = true
		if freed {
			r.Timeline = slices.DeleteFunc(r.Timeline, func(m Message) bool { return !m.Pending })
			r.PrevBatch = "" // From the newest message on
			c.gaps[roomID.String()] = true
		}
	}
	c.emit()
}

// Ignored lists the ignored users.
func (c *Client) Ignored() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for user := range c.ignored {
		out = append(out, user.String())
	}
	slices.Sort(out)
	return out
}

// SetIgnored ignores a user, or stops that. It changes the list the server
// has now, which another client may have changed.
func (c *Client) SetIgnored(ctx context.Context, userID string, on bool) error {
	uid := id.UserID(userID)
	if _, _, err := uid.Parse(); err != nil || strings.ContainsAny(userID, " \t\n") {
		return fmt.Errorf("invalid user ID %q", userID)
	}
	if uid == c.cli.UserID {
		return errors.New("you cannot ignore yourself")
	}
	var list ignoredList
	if err := c.cli.GetAccountData(ctx, event.AccountDataIgnoredUserList.Type, &list); err != nil && errCode(err) != mautrix.MNotFound.ErrCode {
		return err
	}
	if list.Users == nil {
		list.Users = make(map[id.UserID]json.RawMessage)
	}
	if _, ignored := list.Users[uid]; ignored != on {
		if on {
			list.Users[uid] = json.RawMessage("{}")
		} else {
			delete(list.Users, uid)
		}
		if err := c.cli.SetAccountData(ctx, event.AccountDataIgnoredUserList.Type, &list); err != nil {
			return err
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.applyIgnored(list) // Sync brings it too, but the caller shows the result now
	return nil
}
