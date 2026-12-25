package mediacache

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGetFetchesOnce(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "media")
	fetches := 0
	fetch := func() ([]byte, error) { fetches++; return []byte("data"), nil }
	for range 2 {
		// A new cache each time, as after a restart
		if data, err := New(dir, 100).Get("mxc://a/b", fetch); err != nil || string(data) != "data" {
			t.Fatalf("%q %v", data, err)
		}
	}
	if fetches != 1 {
		t.Errorf("fetched %d times", fetches)
	}
	files, _ := os.ReadDir(dir)
	if len(files) != 1 || strings.Contains(files[0].Name(), "mxc") {
		t.Fatalf("files: %v", files)
	}
	if info, _ := files[0].Info(); info.Mode().Perm() != 0600 {
		t.Errorf("mode %v", info.Mode())
	}
}

func TestErrorsAreNotCached(t *testing.T) {
	c := New(t.TempDir(), 100)
	if _, err := c.Get("k", func() ([]byte, error) { return nil, errors.New("offline") }); err == nil {
		t.Fatal("no error")
	}
	if data, err := c.Get("k", func() ([]byte, error) { return []byte("ok"), nil }); err != nil || string(data) != "ok" {
		t.Errorf("%q %v", data, err)
	}
}

func TestTrimKeepsRecentAndForeignFiles(t *testing.T) {
	dir := t.TempDir()
	mine := filepath.Join(dir, "holiday.jpg")
	if err := os.WriteFile(mine, make([]byte, 500), 0600); err != nil {
		t.Fatal(err)
	}
	c := New(dir, 25)
	put := func(key string) {
		_, _ = c.Get(key, func() ([]byte, error) { return make([]byte, 10), nil })
	}
	put("a")
	put("b")
	old := time.Now().Add(-time.Hour)
	_ = os.Chtimes(c.path("a"), old, old)
	_ = os.Chtimes(c.path("b"), old.Add(time.Minute), old.Add(time.Minute))
	put("a") // Used again: b is now the oldest
	put("c")
	exists := func(key string) bool { _, err := os.Stat(c.path(key)); return err == nil }
	if !exists("a") || exists("b") || !exists("c") {
		t.Errorf("a=%v b=%v c=%v", exists("a"), exists("b"), exists("c"))
	}
	c.Clear()
	if exists("a") || exists("c") {
		t.Error("clear left files")
	}
	if _, err := os.Stat(mine); err != nil {
		t.Error("deleted a file that is not ours")
	}
}

func TestNoDisk(t *testing.T) {
	for name, c := range map[string]*Cache{"nil": nil, "too small": New(t.TempDir(), 1), "unwritable": New("/dev/null/x", 100)} {
		if data, err := c.Get("k", func() ([]byte, error) { return []byte("data"), nil }); err != nil || string(data) != "data" {
			t.Errorf("%s: %q %v", name, data, err)
		}
		c.Clear()
	}
}
