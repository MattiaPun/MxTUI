package config

import (
	_ "embed"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/pelletier/go-toml/v2"
)

var ConfigDir string

//go:embed config.toml
var defaultConfig []byte
var AppConfig Config

//go:embed credentials.toml
var defaultCredentials []byte
var AppCredentials Credentials

type Config struct {
	App      App      `toml:"app"`
	Theme    Theme    `toml:"theme" comment:"Format: ['Light color', 'Dark color']"`
	Cache    Cache    `toml:"cache"`
	Keybinds Keybinds `toml:"keybinds"`
}

type Credentials struct {
	Account  Account  `toml:"account"`
	Security Security `toml:"security"`
}

type Account struct {
	Homeserver    string `toml:"homeserver"`
	UserID        string `toml:"user_id"`
	DeviceID      string `toml:"device_id"`
	AccessToken   string `toml:"access_token"`
	RefreshToken  string `toml:"refresh_token" comment:"OAuth / MAS only"`
	OAuthClientID string `toml:"oauth_client_id" comment:"OAuth / MAS only"`
	TokenExpiry   int64  `toml:"token_expiry" comment:"OAuth / MAS only, unix seconds"`
	PickleKey     string `toml:"pickle_key" comment:"Encrypts the local crypto store, generated at login"`
}

func (a Account) LoggedIn() bool {
	return a.Homeserver != "" && a.UserID != "" && a.AccessToken != ""
}

type Security struct {
	RedactCredentialsInLogs bool `toml:"redact_credentials_in_logs"`
}

type App struct {
	Notifications    bool   `toml:"desktop_notifications"`
	TerminalBell     bool   `toml:"terminal_bell"`
	MouseSupport     bool   `toml:"mouse_support"`
	SendReadReceipts bool   `toml:"send_read_receipts"`
	SendTyping       bool   `toml:"send_typing"`
	Markdown         bool   `toml:"markdown"`
	TimestampFormat  string `toml:"timestamp_format" comment:"Go time layout"`
	DateFormat       string `toml:"date_format" comment:"Go time layout of the line between days, empty hides it"`
	DownloadDir      string `toml:"download_dir" comment:"Empty: ~/Downloads"`
	Presence         string `toml:"presence" comment:"online, unavailable or offline at start"`
}

type Theme struct {
	DisplayImages  bool     `toml:"display_images"`
	DisplayAvatars bool     `toml:"display_avatars"`
	Subtle         []string `toml:"subtle"`
	Highlight      []string `toml:"highlight"`
	Special        []string `toml:"special"`
	Filtered       []string `toml:"filtered"`
	Warning        []string `toml:"warning"`
	NickColors     []string `toml:"nick_colors"`
}

type Cache struct {
	Media CacheMedia `toml:"media"`
}

type CacheMedia struct {
	Enabled   bool   `toml:"enabled"`
	Dir       string `toml:"dir" comment:"Empty: <user cache dir>/mxtui/media"`
	MaxSizeMB int    `toml:"max_size_mb" comment:"Upper bound for cached files on disk, 0 disables the disk cache"`
}

type Keybinds struct {
	Global     GlobalKeybinds     `toml:"global"`
	Navigation NavigationKeybinds `toml:"navigation"`
	Search     SearchKeybinds     `toml:"search"`
	Rooms      RoomKeybinds       `toml:"rooms"`
	Messages   MessageKeybinds    `toml:"messages"`
	Composer   ComposerKeybinds   `toml:"composer"`
	Other      OtherKeybinds      `toml:"other"`
}

type GlobalKeybinds struct {
	CycleFocusNext []string `toml:"cycle_focus_next"`
	CycleFocusPrev []string `toml:"cycle_focus_prev"`
	Back           []string `toml:"back"`
	Help           []string `toml:"help"`
	Quit           []string `toml:"quit"`
	HardQuit       []string `toml:"hard_quit"`
}

type NavigationKeybinds struct {
	Up             []string `toml:"up"`
	Down           []string `toml:"down"`
	Top            []string `toml:"top"`
	Bottom         []string `toml:"bottom"`
	Select         []string `toml:"select"`
	GoPageUp       []string `toml:"go_page_up"`
	GoPageDown     []string `toml:"go_page_down"`
	GoHalfPageUp   []string `toml:"go_half_page_up"`
	GoHalfPageDown []string `toml:"go_half_page_down"`
	PrevSpace      []string `toml:"prev_space"`
	NextSpace      []string `toml:"next_space"`
}

type SearchKeybinds struct {
	FocusSearch []string `toml:"focus_search"`
	FilterNext  []string `toml:"filter_next"`
	FilterPrev  []string `toml:"filter_prev"`
}

type RoomKeybinds struct {
	NextUnread        []string `toml:"next_unread"`
	NextHighlight     []string `toml:"next_highlight"`
	RoomInfo          []string `toml:"room_info"`
	JoinRoom          []string `toml:"join_room"`
	CreateRoom        []string `toml:"create_room"`
	LeaveRoom         []string `toml:"leave_room"`
	ToggleFavourite   []string `toml:"toggle_favourite"`
	MarkRead          []string `toml:"mark_read"`
	MarkUnread        []string `toml:"mark_unread"`
	Notifications     []string `toml:"notifications"`
	ToggleLowPriority []string `toml:"toggle_low_priority"`
	ToggleMute        []string `toml:"toggle_mute"`
	CreateDM          []string `toml:"create_dm"`
}

type MessageKeybinds struct {
	Compose         []string `toml:"compose"`
	Reply           []string `toml:"reply"`
	Edit            []string `toml:"edit"`
	Delete          []string `toml:"delete"`
	Report          []string `toml:"report"`
	React           []string `toml:"react"`
	WhoReacted      []string `toml:"who_reacted"`
	Forward         []string `toml:"forward"`
	EndPoll         []string `toml:"end_poll"`
	OpenThread      []string `toml:"open_thread"`
	GoToReply       []string `toml:"go_to_reply"`
	Copy            []string `toml:"copy"`
	CopyLink        []string `toml:"copy_link"`
	Pin             []string `toml:"pin"`
	PinnedMessages  []string `toml:"pinned_messages"`
	OpenMedia       []string `toml:"open_media"`
	SaveMedia       []string `toml:"save_media"`
	UploadFile      []string `toml:"upload_file"`
	PasteImage      []string `toml:"paste_image"`
	ToggleSelection []string `toml:"toggle_selection"`
}

type ComposerKeybinds struct {
	Send           []string `toml:"send"`
	Newline        []string `toml:"newline"`
	Complete       []string `toml:"complete"`
	Cancel         []string `toml:"cancel"`
	ExternalEditor []string `toml:"external_editor"`
	Undo           []string `toml:"undo"`
	SuggestUp      []string `toml:"suggest_up"`
	SuggestDown    []string `toml:"suggest_down"`
}

type OtherKeybinds struct {
	ToggleNotifications []string `toml:"toggle_notifications"`
	TogglePresence      []string `toml:"toggle_presence"`
	VerifySession       []string `toml:"verify_session"`
	Logout              []string `toml:"logout"`
}

func configPath() string      { return filepath.Join(ConfigDir, "config.toml") }
func credentialsPath() string { return filepath.Join(ConfigDir, "credentials.toml") }

func createDefaultConfig(path string, content []byte, label string, permissions os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	if err := os.WriteFile(path, content, permissions); err != nil {
		return err
	}
	log.Printf("[CONFIG] Created default %s config file at %s", label, path)
	return nil
}

// loadInto fills target with the embedded defaults, then the user file on top.
// It returns true when the user file lacked keys that the defaults added.
func loadInto(path string, defaults []byte, target any, label string, perms os.FileMode) (bool, error) {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		if err := createDefaultConfig(path, defaults, label, perms); err != nil {
			return false, fmt.Errorf("failed to create default %s config: %w", label, err)
		}
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return false, fmt.Errorf("could not open %s config: %v", label, err)
	}

	if err := toml.Unmarshal(defaults, target); err != nil {
		return false, fmt.Errorf("could not decode default %s config: %v", label, err)
	}

	// Decode the user file alone too, to detect keys the defaults added
	userOnly := reflect.New(reflect.TypeOf(target).Elem()).Interface()
	if err := toml.Unmarshal(data, userOnly); err != nil {
		return false, fmt.Errorf("could not decode user %s config: %v", label, err)
	}
	if err := toml.Unmarshal(data, target); err != nil {
		return false, fmt.Errorf("could not decode user %s config: %v", label, err)
	}

	return !reflect.DeepEqual(userOnly, target), nil
}

func LoadConfig(configDir string) error {
	ConfigDir = configDir

	changed, err := loadInto(configPath(), defaultConfig, &AppConfig, "app", 0644)
	if err != nil {
		return err
	}
	if changed {
		if err := SaveConfig(configPath(), AppConfig, 0644); err != nil {
			log.Printf("Warning: failed to migrate config file with new defaults: %v", err)
		}
	}

	changed, err = loadInto(credentialsPath(), defaultCredentials, &AppCredentials, "credentials", 0600)
	if err != nil {
		return err
	}
	if changed {
		if err := saveCredentials(); err != nil {
			log.Printf("Warning: failed to migrate credential file with new defaults: %v", err)
		}
	}

	return nil
}

// credMu guards AppCredentials.Account: the client saves new tokens from its
// own goroutines.
var credMu sync.Mutex

func CurrentAccount() Account {
	credMu.Lock()
	defer credMu.Unlock()
	return AppCredentials.Account
}

// SetAccount changes and saves the account.
func SetAccount(acc Account) error {
	credMu.Lock()
	defer credMu.Unlock()
	AppCredentials.Account = acc
	return saveCredentials()
}

// SaveTokens saves the refreshed tokens of a device. A refresh that ends
// after a logout is dropped: the device is not the current one any more.
func SaveTokens(deviceID, refreshToken, accessToken string, expiry time.Time) error {
	credMu.Lock()
	defer credMu.Unlock()
	acc := &AppCredentials.Account
	if acc.DeviceID != deviceID {
		return nil
	}
	acc.RefreshToken, acc.AccessToken, acc.TokenExpiry = refreshToken, accessToken, expiry.Unix()
	return saveCredentials()
}

// saveCredentials writes AppCredentials to credentials.toml with mode 0600.
func saveCredentials() error {
	return SaveConfig(credentialsPath(), AppCredentials, 0600)
}

func SaveConfig(path string, data any, perms os.FileMode) error {
	if path == "" {
		return fmt.Errorf("could not determine path")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	tomlData, err := toml.Marshal(data)
	if err != nil {
		return err
	}
	return writeFile(path, tomlData, perms)
}

// writeFile replaces a file in one step: a crash halfway must not lose the
// login. A symlink stays, the file it points to is replaced.
func writeFile(path string, data []byte, perms os.FileMode) error {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // Gone already after the rename
	_, err = tmp.Write(data)
	err = errors.Join(err, tmp.Chmod(perms), tmp.Sync(), tmp.Close())
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// DataDir returns <user data dir>/mxtui, creating it if needed.
func DataDir() (string, error) {
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".local", "share")
	}
	dir := filepath.Join(base, "mxtui")
	return dir, os.MkdirAll(dir, 0700)
}

// ExpandHome replaces a leading ~ with the home folder.
func ExpandHome(path string) string {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return filepath.Join(home, path[1:])
}
