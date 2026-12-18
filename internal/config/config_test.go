package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	if err := SaveCredentials(); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0600 {
		t.Errorf("credentials mode = %v, want 0600", info.Mode().Perm())
	}
}
