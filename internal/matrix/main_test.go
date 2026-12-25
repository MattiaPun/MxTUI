package matrix

import (
	"os"
	"testing"
)

// TestMain keeps every test away from the data and cache of the user: a
// logout deletes both.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "mxtui-test")
	if err != nil {
		panic(err)
	}
	for _, name := range []string{"HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_CONFIG_HOME"} {
		if err := os.Setenv(name, dir); err != nil {
			panic(err)
		}
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
