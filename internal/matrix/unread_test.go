package matrix

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"git.punjwani.pm/Mattia/MxTUI/internal/config"
)

func TestMarkedUnread(t *testing.T) {
	var saved []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/account_data/m.marked_unread") {
			data, _ := io.ReadAll(r.Body)
			saved = append(saved, string(data))
		}
		_, _ = fmt.Fprint(w, `{}`)
	}))
	defer srv.Close()
	c, err := New(config.Account{Homeserver: srv.URL, UserID: "@me:example.org", AccessToken: "x"}, func(any) {})
	if err != nil {
		t.Fatal(err)
	}
	ctx, room := context.Background(), roomID.String()
	c.applyRoom(roomID, roomUpdate{})
	check := func(when string, want bool, puts int) {
		t.Helper()
		if r := c.snapshot()[0]; r.Marked != want || r.HasUnread() != want || len(saved) != puts {
			t.Errorf("%s: marked=%v unread=%v saved=%v", when, r.Marked, r.HasUnread(), saved)
		}
	}

	c.applyRoomAccountData(roomID, events(t, `{"type":"com.famedly.marked_unread","content":{"unread":true}}`))
	check("old name", true, 0)
	c.applyRoomAccountData(roomID, events(t, `{"type":"m.marked_unread","content":{"unread":false}}`, `{"type":"com.famedly.marked_unread","content":{"unread":true}}`))
	check("both names", false, 0)

	if err := c.SetUnread(ctx, room, true); err != nil {
		t.Fatal(err)
	}
	check("marked", true, 1)
	if err := c.MarkRoomRead(ctx, room); err != nil { // No message is loaded: the mark goes all the same
		t.Fatal(err)
	}
	check("read without messages", false, 2)

	c.applyRoom(roomID, roomUpdate{Timeline: events(t, textEvent("$1", "bob", 1000, "one", ""))})
	if err := c.SetUnread(ctx, room, true); err != nil {
		t.Fatal(err)
	}
	for range 2 { // Without a mark there is nothing to save
		if err := c.MarkRead(ctx, room, "$1"); err != nil {
			t.Fatal(err)
		}
		check("read", false, 4)
	}
}
