package matrix

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"os"

	"maunium.net/go/mautrix/crypto"
)

// Room keys in a file that other Matrix clients read and write too:
// https://spec.matrix.org/v1.16/client-server-api/#key-exports

const (
	maxKeyFile    = 100 << 20 // Over 100,000 keys
	keyFileHeader = 1 + 16 + 16 + 4
	keyFileHash   = 32
	maxKeyRounds  = 10_000_000 // Clients use 100,000 to 500,000
)

var (
	errNoPassphrase = errors.New("enter a passphrase: it protects the file")
	errNotKeyFile   = errors.New("this is not a room key file, or a part of it is missing")
)

// ExportKeys writes every room key of this session to a new file, encrypted
// with the passphrase, and returns how many. It never replaces a file.
func (c *Client) ExportKeys(ctx context.Context, path, passphrase string) (count int, err error) {
	mach := c.refs().mach
	if mach == nil {
		return 0, errNoCrypto
	}
	if passphrase == "" {
		return 0, errNoPassphrase
	}
	sessions, err := mach.CryptoStore.GetAllGroupSessions(ctx).AsList()
	if err != nil {
		return 0, err
	}
	data, err := crypto.ExportKeys(passphrase, sessions)
	if errors.Is(err, crypto.ErrNoSessionsForExport) {
		return 0, errors.New("this session has no room keys yet")
	} else if err != nil {
		return 0, err
	}

	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return 0, err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		_ = os.Remove(path) // Ours: O_EXCL made it
		return 0, err
	}
	return len(sessions), nil
}

// ImportKeys reads a room key file. It returns how many of its keys are
// stored now and how many it holds. Each stored key reports itself to
// onSessionReceived, which retries its messages and wakes the key backup.
func (c *Client) ImportKeys(ctx context.Context, path, passphrase string) (count, total int, err error) {
	mach := c.refs().mach
	if mach == nil {
		return 0, 0, errNoCrypto
	}
	if passphrase == "" {
		return 0, 0, errors.New("enter the passphrase of the file")
	}
	info, err := os.Stat(path)
	if err != nil {
		return 0, 0, err
	}
	if !info.Mode().IsRegular() {
		return 0, 0, fmt.Errorf("%s is not a file", path)
	}
	if info.Size() > maxKeyFile {
		return 0, 0, fmt.Errorf("the file is too large for room keys: over %d MB", maxKeyFile>>20)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, 0, err
	}
	// mautrix wants exactly one line break at the end
	data = append(bytes.TrimSpace(data), '\n')
	if err := checkKeyFile(data); err != nil {
		return 0, 0, err
	}

	defer func() { // mautrix trusts the decrypted list, a null in it panics
		if r := recover(); r != nil {
			log.Printf("[CRYPTO] Room key import: %v", r)
			err = errNotKeyFile
		}
	}()
	count, total, err = mach.ImportKeys(ctx, passphrase, data)
	switch {
	case errors.Is(err, crypto.ErrMismatchingExportHash):
		err = errors.New("wrong passphrase, or the file is damaged")
	case errors.Is(err, crypto.ErrMissingExportPrefix), errors.Is(err, crypto.ErrMissingExportSuffix):
		err = errNotKeyFile
	}
	return count, total, err
}

// checkKeyFile catches what mautrix does not check: it panics on a short
// file, and works for hours on a file that asks for billions of rounds.
func checkKeyFile(data []byte) error {
	_, body, ok := bytes.Cut(data, []byte("\n"))
	end := bytes.LastIndex(body, []byte("-----END"))
	if !ok || end < 0 {
		return errNotKeyFile
	}
	raw, err := base64.StdEncoding.DecodeString(string(body[:end])) // Skips line breaks
	if err != nil || len(raw) < keyFileHeader+keyFileHash {
		return errNotKeyFile
	}
	if rounds := binary.BigEndian.Uint32(raw[keyFileHeader-4:]); rounds == 0 || rounds > maxKeyRounds {
		return fmt.Errorf("the file asks for %d passphrase rounds, at most %d are allowed", rounds, maxKeyRounds)
	}
	return nil
}
