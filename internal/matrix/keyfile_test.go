package matrix

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/crypto/olm"
	"maunium.net/go/mautrix/event"
)

// Keys go from one session to another through a file, and unlock messages.
func TestRoomKeyFile(t *testing.T) {
	ctx := context.Background()
	const pass = " correct horse "
	path := filepath.Join(t.TempDir(), "keys.txt")

	from := testClient(t)
	if _, err := from.ExportKeys(ctx, path, pass); !errors.Is(err, errNoCrypto) {
		t.Errorf("export without encryption: %v", err)
	}
	withMachine(t, from)
	if _, err := from.ExportKeys(ctx, path, pass); err == nil {
		t.Error("exported no keys")
	}
	sess, err := olm.NewOutboundGroupSession()
	if err != nil {
		t.Fatal(err)
	}
	igs, err := crypto.NewInboundGroupSession("sender", "signing", roomID, sess.Key(), 0, 0, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := from.mach.StoreGroupSession(ctx, igs); err != nil {
		t.Fatal(err)
	}
	if _, err := from.ExportKeys(ctx, path, ""); err == nil {
		t.Error("exported without a passphrase")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a failed export left a file: %v", err)
	}
	if n, err := from.ExportKeys(ctx, path, pass); n != 1 || err != nil {
		t.Fatalf("exported %d keys, err %v", n, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Errorf("key file mode: %v, %v", info.Mode(), err)
	}
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := from.ExportKeys(ctx, path, pass); !errors.Is(err, os.ErrExist) {
		t.Errorf("export over a file: %v", err)
	}
	if now, _ := os.ReadFile(path); !bytes.Equal(now, good) {
		t.Error("the file that was there changed")
	}

	to := testClient(t)
	withMachine(t, to)
	wake := make(chan struct{}, 1)
	to.mu.Lock()
	to.backupWake = wake
	to.applyRoom(roomID, roomUpdate{Timeline: []*event.Event{megolm(t, sess, "$1", "secret")}})
	to.mu.Unlock()

	read := func(data []byte, pass string) (int, int, error) {
		t.Helper()
		file := filepath.Join(t.TempDir(), "import.txt")
		if err := os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
		return to.ImportKeys(ctx, file, pass)
	}
	if _, _, err := read(good, "wrong"); err == nil || !strings.Contains(err.Error(), "wrong passphrase") {
		t.Errorf("wrong passphrase: %v", err)
	}
	if _, _, err := read(good, ""); err == nil {
		t.Error("imported without a passphrase")
	}
	if _, _, err := to.ImportKeys(ctx, t.TempDir(), pass); err == nil {
		t.Error("imported a folder")
	}

	// Cut anywhere, with and without the last line: an error, never a panic
	const begin, end = "-----BEGIN MEGOLM SESSION DATA-----\n", "-----END MEGOLM SESSION DATA-----\n"
	for _, n := range []int{0, 1, 10, len(begin), len(begin) + 4, len(begin) + 48, len(begin) + 88, len(begin) + 100, len(good) / 2} {
		for _, tail := range []string{"", end} {
			if _, _, err := read([]byte(string(good[:n])+tail), pass); err == nil {
				t.Errorf("imported a file cut at %d, end line %v", n, tail != "")
			}
		}
	}
	raw := make([]byte, 100) // Asks for 4 billion rounds
	raw[0] = 1
	copy(raw[33:], "\xff\xff\xff\xff")
	if _, _, err := read([]byte(begin+base64.StdEncoding.EncodeToString(raw)+"\n"+end), pass); err == nil || !strings.Contains(err.Error(), "rounds") {
		t.Errorf("endless passphrase rounds: %v", err)
	}
	null, err := crypto.EncryptKeyExport(pass, []byte("[null]"))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := read(null, pass); !errors.Is(err, errNotKeyFile) {
		t.Errorf("null key: %v", err)
	}
	if len(wake) != 0 {
		t.Error("a failed import woke the key backup")
	}

	// Windows line breaks, and none at the end
	windows := bytes.ReplaceAll(bytes.TrimSpace(good), []byte("\n"), []byte("\r\n"))
	if n, total, err := read(windows, pass); n != 1 || total != 1 || err != nil {
		t.Fatalf("imported %d of %d keys, err %v", n, total, err)
	}
	waitFor(t, func() bool {
		got := to.Timeline(roomID.String())
		return len(got) == 1 && got[0].Body == "secret"
	})
	if len(wake) != 1 {
		t.Error("the import did not wake the key backup")
	}
}
