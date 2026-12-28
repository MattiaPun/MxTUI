package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadConfigDefaults(t *testing.T) {
	dir := t.TempDir()
	if err := LoadConfig(dir); err != nil {
		t.Fatal(err)
	}
	if AppConfig.App.TimestampFormat != "15:04" {
		t.Errorf("timestamp default = %q", AppConfig.App.TimestampFormat)
	}
	if len(AppConfig.Keybinds.Global.HardQuit) == 0 {
		t.Error("hard_quit keybind missing")
	}
	info, err := os.Stat(filepath.Join(dir, "credentials.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Errorf("credentials mode = %v, want 0600", info.Mode().Perm())
	}
}

func TestLoadConfigUserOverrideAndMigration(t *testing.T) {
	dir := t.TempDir()
	user := "[app]\nmarkdown = false\n"
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(user), 0644); err != nil {
		t.Fatal(err)
	}
	AppConfig = Config{}
	if err := LoadConfig(dir); err != nil {
		t.Fatal(err)
	}
	if AppConfig.App.Markdown {
		t.Error("user override markdown=false lost")
	}
	if !AppConfig.App.SendTyping {
		t.Error("missing key did not get default")
	}
	data, _ := os.ReadFile(filepath.Join(dir, "config.toml"))
	if !strings.Contains(string(data), "send_typing") {
		t.Error("config file was not migrated with new defaults")
	}
}

func TestSaveCredentialsMode(t *testing.T) {
	dir := t.TempDir()
	if err := LoadConfig(dir); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "credentials.toml")
	_ = os.Chmod(path, 0644)
	AppCredentials.Account.AccessToken = "secret"
	if err := saveCredentials(); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0600 {
		t.Errorf("credentials mode = %v, want 0600", info.Mode().Perm())
	}
}

// Dotfile managers link the config: keep the link, replace its target.
func TestSaveKeepsSymlink(t *testing.T) {
	dir := t.TempDir()
	target, link := filepath.Join(dir, "real.toml"), filepath.Join(dir, "link.toml")
	if err := os.WriteFile(target, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(link, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(link)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Error("the link was replaced by a file")
	}
	data, _ := os.ReadFile(target)
	if info, _ := os.Stat(target); string(data) != "new" || info.Mode().Perm() != 0600 {
		t.Errorf("target = %q, mode %v", data, info.Mode())
	}
	if files, _ := os.ReadDir(dir); len(files) != 2 {
		t.Error("temporary file left behind")
	}
}

func TestSaveTokensAfterLogout(t *testing.T) {
	if err := LoadConfig(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if err := SetAccount(Account{DeviceID: "DEV", AccessToken: "old"}); err != nil {
		t.Fatal(err)
	}
	if err := SaveTokens("DEV", "r", "new", time.Unix(9, 0)); err != nil || CurrentAccount().AccessToken != "new" {
		t.Errorf("not saved: %+v, %v", CurrentAccount(), err)
	}
	if err := SetAccount(Account{}); err != nil {
		t.Fatal(err)
	}
	if err := SaveTokens("DEV", "r", "late", time.Unix(9, 0)); err != nil || CurrentAccount() != (Account{}) {
		t.Errorf("a late refresh undid the logout: %+v, %v", CurrentAccount(), err)
	}
}

// A config from before has no line for the new keys; [] turns one off.
func TestNewKeys(t *testing.T) {
	load := func(user string) (MessageKeybinds, ComposerKeybinds) {
		t.Helper()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(user), 0644); err != nil {
			t.Fatal(err)
		}
		for range 2 { // The second time from the migrated file
			AppConfig = Config{}
			if err := LoadConfig(dir); err != nil {
				t.Fatal(err)
			}
		}
		return AppConfig.Keybinds.Messages, AppConfig.Keybinds.Composer
	}
	msg, comp := load("[keybinds.messages]\nreact = ['r']\n")
	for name, keys := range map[string][]string{"who_reacted": msg.WhoReacted, "forward": msg.Forward, "end_poll": msg.EndPoll, "suggest_up": comp.SuggestUp, "suggest_down": comp.SuggestDown} {
		if len(keys) == 0 {
			t.Errorf("%s has no default", name)
		}
	}
	msg, comp = load("[keybinds.messages]\nwho_reacted = []\nforward = []\nend_poll = []\n[keybinds.composer]\nsuggest_up = []\nsuggest_down = []\n")
	if n := len(msg.WhoReacted) + len(msg.Forward) + len(msg.EndPoll) + len(comp.SuggestUp) + len(comp.SuggestDown); n != 0 {
		t.Errorf("%d keys although turned off: %+v %+v", n, msg, comp)
	}
}
