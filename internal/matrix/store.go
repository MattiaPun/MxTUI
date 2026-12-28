package matrix

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/MattiaPun/MxTUI/internal/config"
	"go.mau.fi/util/dbutil"
	"maunium.net/go/mautrix/crypto/cryptohelper"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
	"maunium.net/go/mautrix/sqlstatestore"
	_ "modernc.org/sqlite" // Pure Go SQLite, keeps the binary static
)

// Local files in the data dir. Both belong to one login (one device) and
// are removed on logout and before a new login.
const (
	cryptoDBFile = "crypto.db"  // Olm account, sessions, device keys (encrypted with the pickle key)
	stateFile    = "state.json" // Room list, timelines and sync tokens
)

// stateVersion grows when sync asks for more room state than before. Older
// files keep their rooms, but sync starts over to fetch what they lack, and
// the messages come again in the current form.
const stateVersion = 4

// Timeline messages kept per room in the state file.
const savedTimeline = 100

// Waiting relations kept per room, the newest: the file must not grow for good.
const savedPending = 500

// savedState is the state file. Sync tokens are saved together with the room
// state they belong to, so a restart continues exactly where it stopped.
type savedState struct {
	Version  int         `json:"version"`
	UserID   id.UserID   `json:"user_id"`
	DeviceID id.DeviceID `json:"device_id"`

	Pos           string `json:"pos,omitempty"`             // Sliding sync connection position
	ToDeviceSince string `json:"to_device_since,omitempty"` // Sliding sync to_device extension
	NextBatch     string `json:"next_batch,omitempty"`      // /sync v2

	Direct map[id.RoomID]bool      `json:"direct"`
	Ignore map[id.UserID]bool      `json:"ignored,omitempty"`
	Rooms  map[id.RoomID]*roomData `json:"rooms"`
	Rules  json.RawMessage         `json:"push_rules,omitempty"`
}

func dataPath(name string) (string, error) {
	dir, err := config.DataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, name), nil
}

// WipeLocalState deletes the crypto store and the saved sync state.
func WipeLocalState() error {
	var errs []error
	for _, name := range []string{stateFile, cryptoDBFile, cryptoDBFile + "-wal", cryptoDBFile + "-shm"} {
		path, err := dataPath(name)
		if err == nil {
			err = os.Remove(path)
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	if cache, err := mediaCache(); err == nil { // Pictures of the account
		cache.Clear()
	}
	if dir, err := openedDir(); err == nil {
		errs = append(errs, os.RemoveAll(dir))
	}
	return errors.Join(errs...)
}

// loadState restores rooms and sync tokens from the state file. A missing,
// unreadable or foreign file means a fresh initial sync.
func (c *Client) loadState() {
	path, err := dataPath(stateFile)
	if err != nil {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var st savedState
	if json.Unmarshal(data, &st) != nil || st.UserID != c.cli.UserID || st.DeviceID != c.cli.DeviceID {
		return
	}

	if st.Version != stateVersion {
		st.Pos, st.NextBatch = "", ""
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if st.Rules != nil {
		c.applyPushRules(st.Rules)
	}
	c.slide.pos, c.slide.toDeviceSince, c.nextBatch = st.Pos, st.ToDeviceSince, st.NextBatch
	c.ignored = st.Ignore
	if st.Direct != nil {
		c.direct = st.Direct
	}
	for roomID, r := range st.Rooms {
		r.ID = roomID
		r.Order = min(r.Order, time.Now().UnixMilli())
		if st.Version != stateVersion {
			r.Timeline, r.PrevBatch, r.UTD, r.Pending = nil, "", nil, nil
		}
		if r.Members == nil {
			r.Members = make(map[id.UserID]string)
		}
		c.rooms[roomID] = r
		c.changed[roomID.String()] = true
	}
	c.emit()
}

// saveState writes the state file atomically. Only the newest messages of
// each room are kept; their prev_batch is dropped, so back-pagination
// starts from the newest event and skips what is already buffered.
func (c *Client) saveState() error {
	c.saveMu.Lock() // Autosave and Stop share the temp file
	defer c.saveMu.Unlock()
	path, err := dataPath(stateFile)
	if err != nil {
		return err
	}

	c.mu.Lock()
	st := savedState{
		Version:       stateVersion,
		Rules:         c.rawRules,
		UserID:        c.cli.UserID,
		DeviceID:      c.cli.DeviceID,
		Pos:           c.slide.pos,
		ToDeviceSince: c.slide.toDeviceSince,
		NextBatch:     c.nextBatch,
		Direct:        c.direct,
		Ignore:        c.ignored,
		Rooms:         make(map[id.RoomID]*roomData, len(c.rooms)),
	}
	for roomID, r := range c.rooms {
		saved := *r
		if len(saved.Timeline) > savedTimeline {
			saved.Timeline = saved.Timeline[len(saved.Timeline)-savedTimeline:]
			saved.PrevBatch = ""
		}
		// A local echo still sending would show as sending forever
		saved.Timeline = slices.DeleteFunc(slices.Clone(saved.Timeline), func(m Message) bool { return m.Pending })
		if n := len(saved.Pending) - savedPending; n > 0 {
			saved.Pending = slices.Clone(saved.Pending)
			slices.SortStableFunc(saved.Pending, func(a, b *event.Event) int { return cmp.Compare(a.Timestamp, b.Timestamp) })
			saved.Pending = saved.Pending[n:]
		}
		saved.UTD = nil
		for _, m := range saved.Timeline {
			if evt, ok := r.UTD[id.EventID(m.ID)]; ok {
				if saved.UTD == nil {
					saved.UTD = make(map[id.EventID]*event.Event)
				}
				saved.UTD[evt.ID] = evt
			}
		}
		st.Rooms[roomID] = &saved
	}
	data, err := json.Marshal(st)
	c.dirty = false
	c.mu.Unlock()
	if err != nil {
		return err
	}

	// ponytail: decrypted messages and waiting relations are saved in clear
	// text, protected by the file mode only, for an instant timeline after a restart. Encrypt
	// the file with the pickle key if the data dir is not trusted.
	tmp := path + ".tmp"
	err = os.WriteFile(tmp, data, 0600)
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		c.mu.Lock()
		c.dirty = true // Try again at the next autosave
		c.mu.Unlock()
	}
	return err
}

// openCrypto opens the crypto store and installs its state store on the
// client. Start calls it before any other goroutine runs: mautrix reads
// cli.StateStore unlocked in JoinRoom, LeaveRoom, CreateRoom and more, so
// it must not change once the UI can call them. The Olm account loads
// later, in startCrypto, because that needs the server.
func (c *Client) openCrypto(ctx context.Context) (*cryptohelper.CryptoHelper, error) {
	if c.pickleKey == "" {
		return nil, errors.New("no pickle key, log in again")
	}
	path, err := dataPath(cryptoDBFile)
	if err != nil {
		return nil, err
	}
	// Create it private; SQLite gives the -wal and -shm files the same mode
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	_ = f.Close()
	_ = os.Chmod(path, 0600) // Older files from before this check
	raw, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	db, err := dbutil.NewWithDB(raw, "sqlite")
	if err != nil {
		_ = raw.Close()
		return nil, err
	}
	helper, err := cryptohelper.NewCryptoHelper(c.cli, []byte(c.pickleKey), db) // Sets cli.StateStore
	if err == nil {
		// helper.Init upgrades it too, but a join may write to it before that
		err = c.cli.StateStore.(*sqlstatestore.SQLStateStore).Upgrade(ctx)
	}
	if err != nil {
		c.cli.StateStore = nil
		_ = db.Close()
		return nil, fmt.Errorf("crypto: %w", err)
	}
	c.db = db
	return helper, nil
}
