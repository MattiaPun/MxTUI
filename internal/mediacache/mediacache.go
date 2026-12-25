// Package mediacache keeps downloaded media files on disk, so each one is
// fetched once. It stores the bytes as the server sent them: media of
// encrypted rooms stays encrypted on disk.
package mediacache

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// fileExt marks our files. The folder can be set by the user, so nothing
// without it is ever deleted.
const fileExt = ".mxmedia"

// Cache is safe for concurrent use. A nil Cache only fetches.
type Cache struct {
	dir string
	max int64
	mu  sync.Mutex // Serializes trimming
}

// New stores up to maxBytes in dir, which is created on the first write.
func New(dir string, maxBytes int64) *Cache {
	return &Cache{dir: dir, max: maxBytes}
}

// path hides the media ID: file names show nothing about the content.
func (c *Cache) path(key string) string {
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(c.dir, hex.EncodeToString(sum[:16])+fileExt)
}

// Get returns the cached bytes of key, or fetches and stores them.
func (c *Cache) Get(key string, fetch func() ([]byte, error)) ([]byte, error) {
	if c == nil {
		return fetch()
	}
	path := c.path(key)
	if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
		now := time.Now()
		_ = os.Chtimes(path, now, now) // Trimming drops the least recently used
		return data, nil
	}
	data, err := fetch()
	if err != nil {
		return nil, err
	}
	c.write(path, data)
	return data, nil
}

// Drop removes one entry, such as a file that turned out to be broken.
func (c *Cache) Drop(key string) {
	if c != nil {
		_ = os.Remove(c.path(key))
	}
}

// Clear removes every cached file.
func (c *Cache) Clear() {
	if c != nil {
		c.trim(0)
	}
}

// write ignores failures: without the disk everything still works, slower.
func (c *Cache) write(path string, data []byte) {
	if int64(len(data)) > c.max || os.MkdirAll(c.dir, 0700) != nil {
		return
	}
	tmp, err := os.CreateTemp(c.dir, "*.tmp"+fileExt) // Mode 0600
	if err != nil {
		return
	}
	_, err = tmp.Write(data)
	if closeErr := tmp.Close(); err != nil || closeErr != nil || os.Rename(tmp.Name(), path) != nil {
		_ = os.Remove(tmp.Name())
		return
	}
	c.trim(c.max)
}

// trim drops the least recently used files until the rest fits limit.
func (c *Cache) trim(limit int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		return
	}
	var files []os.FileInfo
	var total int64
	for _, e := range entries {
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() && strings.HasSuffix(e.Name(), fileExt) {
			files = append(files, info)
			total += info.Size()
		}
	}
	slices.SortFunc(files, func(a, b os.FileInfo) int { return a.ModTime().Compare(b.ModTime()) })
	for _, f := range files {
		if total <= limit {
			return
		}
		if os.Remove(filepath.Join(c.dir, f.Name())) == nil {
			total -= f.Size()
		}
	}
}
