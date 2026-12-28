# MxTUI — Planning Document

> Name: **MxTUI** (module `github.com/MattiaPun/MxTUI`, binary `mxtui`, config `~/.config/mxtui`, env prefix `MXTUI_`). Layout: **Draft C**. Input: vim-like modes. Secrets: `credentials.toml`.
>
> Status: phases 0 to 7 done, see section 12. Section 13 is the plan of phase 7.

A lightweight, keyboard-first Matrix client for the terminal. It reuses SubTUI's look (rounded lipgloss borders, pixel-mosaic images, centered popups; layout is Draft C: spaces rail, room list, timeline + composer, thread panel) and its coding style (one Bubble Tea `model`, `update_keys.go`/`update_messages.go`/`view.go` split, `tea.Cmd` wrappers around a thin API package, an embedded TOML config with keybinds and theme).

---

## 1. Goals and non-goals

**Goals**
- Daily-driver Matrix client: DMs, rooms, spaces, E2EE, media, notifications.
- Same feel as SubTUI: vim-style keys, fully remappable, themeable, mouse optional.
- One static binary (`CGO_ENABLED=0`), same release targets as SubTUI (linux/darwin/freebsd, amd64/arm64, deb/rpm/apk/nix).
- Works on matrix.org, Synapse, Conduit/Conduwuit/Tuwunel, Dendrite.
- Fast startup on large accounts through **sliding sync** (MSC4186), with classic `/sync` v2 as a fallback.
- Full **device verification**: SAS emoji, QR, recovery key, and cross-signing trust for other users.

**Non-goals (v1)**
- VoIP / Element Call.
- Multiple accounts at once (the config allows one account; revisit after v1).
- Widgets, polls creation, location sharing (render them as plain text fallbacks).
- Room admin UI beyond the basics (name, topic and the role of a member; no other power levels).

---

## 2. Tech stack

| Concern | Choice | Why |
|---|---|---|
| Language | Go 1.27 | mautrix v0.34 uses `encoding/json/v2`, which 1.26 lacks by default |
| TUI | Bubble Tea v2: `charm.land/bubbletea/v2`, `charm.land/bubbles/v2` (textinput, textarea), `charm.land/lipgloss/v2` | SubTUI is still on v1 |
| Overlays | `lipgloss/v2` compositor, see `modal.go` | No extra dependency; every popup fits the terminal |
| Mouse | `lrstanley/bubblezone` | Same as SubTUI |
| Images | Bubble Tea `View.Images` + `golang.org/x/image/webp` | Sharp pictures where the terminal can show them, half blocks elsewhere |
| Config | `pelletier/go-toml/v2`, embedded defaults | Same as SubTUI |
| Notifications | `gen2brain/beeep` | Same as SubTUI |
| Clipboard | `atotto/clipboard` | Same as SubTUI |
| Matrix | `maunium.net/go/mautrix` | Most complete Go SDK: sync, E2EE, cross-signing, SAS verification, key backup |
| Crypto | mautrix `cryptohelper` with **goolm** (`-tags goolm`) | Pure Go Olm/Megolm, keeps `CGO_ENABLED=0` |
| Verification | mautrix `crypto/verificationhelper` | SAS emoji/decimal and QR verification, in-room and to-device |
| QR rendering | `rsc.io/qr` (small, pure Go) | Draw QR codes with Unicode half blocks for phone scanning |
| Sync | Own sliding sync client (MSC4186) + mautrix `/sync` v2 fallback | mautrix-go has no sliding sync client (confirmed in v0.34) |
| Local DB | SQLite through `modernc.org/sqlite` | Crypto store and state cache without cgo (confirmed in phase 0) |
| Markdown out | `yuin/goldmark` | Matrix `formatted_body` needs HTML |
| HTML in | `golang.org/x/net/html` | Render incoming `formatted_body` to styled text |

**Phase 0 must verify** that mautrix's `dbutil` and `cryptohelper` accept a pure-Go SQLite driver and that `-tags goolm` builds clean with `CGO_ENABLED=0`. Everything else depends on this. If it fails, the fallback is cgo + libolm, which means dropping the static-binary goal and adding `libolm` as a package dependency, as SubTUI does with `mpv`.

---

## 3. Feature list

Grouped by phase. Each phase is shippable.

### Phase 0: Skeleton
- `main.go` with the same flags as SubTUI: `-c <config dir>`, `-debug` (logs to `mxtui.log`), `-v`.
- `MXTUI_CONFIG` env var. Precedence: flag, then env, then `~/.config/mxtui`.
- Embedded `config.toml` and `credentials.toml`, written to disk on first run (same `LoadConfig`/`SaveConfig` as SubTUI).
- Theme loading (`subtle`, `highlight`, `special`, `filtered`, light/dark pairs).
- Single-instance lock. Unlike SubTUI, a second instance must **exit with an error**, not run read-only. Two processes on one crypto store corrupt Olm sessions.
- Empty three-pane layout that renders and resizes. "Terminal too small" screen.
- CI: golangci-lint on PRs, goreleaser on tags (copy SubTUI's workflows).

### Phase 1: Login and sync (MVP read-only)
- Login screen in SubTUI's login box style. Fields: homeserver, username, password.
- `.well-known` discovery from the user ID (`@user:server` fills the homeserver).
- Login methods, cycled like SubTUI's auth types:
  - Password (`m.login.password`).
  - SSO / token login (`m.login.sso`): open the browser, catch the redirect on a loopback port.
  - OAuth 2.0 / MAS (next-gen auth, required by matrix.org): **device authorization grant** through mautrix's built-in OAuth client. The user opens a URL on any device and approves; no loopback server needed. matrix.org supports it.
- Store the access token, device ID and user ID in `credentials.toml` (mode 0600). Never store the password.
- Logout (with confirmation popup) that invalidates the token and wipes local state.
- Background sync loop in a goroutine, feeding events to the program through `p.Send`, the same pattern SubTUI uses for MPRIS and Discord.
- **Sliding sync first** (simplified sliding sync, MSC4186, `/_matrix/client/unstable/org.matrix.simplified_msc3575/sync`):
  - Detect support at login (`/versions` unstable feature `org.matrix.simplified_msc3575`). Otherwise fall back to `/sync` v2 behind the same interface.
  - One room list sorted by activity (`by_recency`), with a window that grows as the room list scrolls. Request only `required_state` the UI shows: name, avatar, topic, encryption, membership, power levels, canonical alias.
  - `room_subscriptions` for the open room with a larger `timeline_limit`. Drop the subscription when the room closes.
  - Extensions: `e2ee` (device lists, one-time key counts), `to_device` (with `since` token), `account_data`. E2EE and verification depend on these. `receipts` and `typing` move to phase 2, which shows them.
  - Feed to-device events, device list changes and OTK counts to the mautrix `OlmMachine` by hand. The `cryptohelper` normally gets these from `/sync` v2.
  - Persist `pos` and the `to_device` `since` token. Handle `M_UNKNOWN_POS` by restarting the connection without losing to-device state.
  - Sync status in the timeline header shows the mode: `sliding sync`, `sync v2` or `offline`.
- Persist sync tokens so restarts are incremental.
- Room list: name, unread count, highlight count, last activity order.
- Timeline: text messages, notices, emotes, membership changes, topic and name changes, redacted placeholders.
- Back-pagination (scroll up loads older messages), like SubTUI's page offset.
- Connection status in the timeline header (syncing / offline / error).

### Phase 2: Sending and interaction
- Composer at the bottom (replaces SubTUI's player bar). Multiline with `textarea`. `enter` sends, `alt+enter` or `shift+enter` inserts a newline (both remappable).
- Markdown to HTML (`formatted_body`) with goldmark. Plain `body` always sent too.
- Slash commands: `/me`, `/join`, `/leave`, `/invite`, `/nick`, `/topic`, `/dm`, `/react`, `/shrug`, `/plain`, `/html`.
- Reply (`R`), edit own message (`e`), delete/redact (`d`, with confirmation), react (`r`, popup with recent emoji plus free input).
- Rendering of replies (quoted header), edits ("(edited)"), reactions (aggregated under the message).
- Read receipts: send when a room is viewed. Show "seen by" for the last message. Request the sliding sync `receipts` extension.
- Typing notifications: send while typing, show "X is typing..." above the composer. Request the sliding sync `typing` extension.
- Tab-completion for `@mentions`, `#room` aliases, `:emoji:`, and slash commands.
- Mentions and pills render with the `special` color. Own-name highlights use `highlight`.
- Visual selection mode (`v`) to copy messages, reusing SubTUI's selection anchor/map pattern.
- Copy message text or event link (`y`, `Y`).
- Live filter in the search bar over the room list (reuse SubTUI's debounced live search).

### Phase 3: End-to-end encryption
- mautrix `cryptohelper` init after login. Decrypt on receive, encrypt on send.
- Show "Unable to decrypt" placeholders. Retry when keys arrive.
- Cross-signing bootstrap on first login (master, self-signing, user-signing keys), stored in SSSS.
- **Verification** (built on mautrix `verificationhelper`, rendered as popups like Draft C):
  - Unverified new session on startup: a notice in the header; `ctrl+v` opens a popup with three choices: verify with another device, enter the recovery key or passphrase, or skip.
  - SAS emoji: start or accept from either side. Show the 7 emoji with names (names matter: not every terminal draws every emoji). Fall back to the decimal form if the other client asks for it.
  - QR: show our QR code in the terminal (Unicode half blocks) for a phone to scan, then confirm "they scanned it". A TUI cannot scan, so we never scan.
  - Incoming requests (to-device for own devices, in-room `m.key.verification.request` for other users) show a notice in the header (`ctrl+v` opens the popup) and a desktop notification. No popup opens by itself, so it cannot take a key meant for something else.
  - Verify other users from the member list or the room info view. Trust spreads through cross-signing.
  - Cancel, timeout (10 minutes) and mismatch all end with a clear message and send `m.key.verification.cancel`.
  - Trust shown everywhere: room header (`E2E verified` / `unverified sessions`), per-message shield, member list markers, device list.
  - Warn, and require confirmation, when a verified user gets a new unverified device or changes their identity keys.
- Server-side key backup: create, restore with recovery key or passphrase.
- Recovery key: create, show once (with copy to clipboard), reset.
- Shield markers per message (verified / unverified device / unencrypted in an encrypted room), using theme colors.
- Device list popup: rename, verify, sign out other devices.
- Encrypted room creation by default for DMs.

### Phase 4: Rooms, DMs and spaces
- Sidebar sections like SubTUI's `ALBUMS` / `PLAYLISTS`: **FAVOURITES**, **DIRECT**, **ROOMS**, **LOW PRIORITY**, **INVITES**.
- Spaces: the spaces rail (section 4). Space hierarchy from `/hierarchy`; sliding sync list filtered by space. "Home" shows all rooms. Navigate the rail with `[` / `]` or by focusing it.
- Accept / decline invites.
- Join by alias or ID. Room directory search popup.
- Create room and create DM popups.
- Leave, forget, mute, favourite, low-priority (room tags), mark as read.
- Room info overlay (full screen, like SubTUI's media player view): avatar, topic, members, encryption state, notification settings.
- Member list with power levels, presence and display names. Start DM from member.
- Invite, kick, ban (with reason prompt), if power level allows.

### Phase 5: Media
- Images: mosaic preview inline in the timeline (toggle in config, like `display_album_art`). Thumbnails from `/_matrix/client/v1/media/thumbnail` (authenticated media).
- Avatars: small mosaic avatar in the room info view and the bottom bar.
- Files, video, audio: show name and size. `o` opens with `xdg-open` / `open`. `s` saves to the download dir.
- Upload: `/upload <path>` and a file path prompt. Encrypt attachments in E2EE rooms.
- Media cache on disk with a size cap (reuse SubTUI's `covercache` design almost as is).
- Full-quality images where the terminal can show them.

### Phase 6: Notifications and polish
- Desktop notifications through beeep, following push rules (`m.push_rules`): mentions, keywords, DMs. Toggle with `s` like SubTUI.
- Terminal bell option.
- Unread jump: `ctrl+a` (next unread), `ctrl+h` (next highlight).
- Threads: thread summary on the root message, open the thread in the main pane, reply in thread.
- Message search (server-side `/search`) in the room list filter `< Messages >`.
- Presence: own presence toggle, show online dots in DM list.
- Help overlay (`?`) generated from the active keybinds.
- Configurable timestamps, date separators, nick colors (hash of user ID into a theme palette).
- Spoilers, code blocks with background, blockquotes, lists from HTML.
- Room-level notification settings popup (all / mentions / mute).

### Later / maybe
- Multiple accounts.
- ~~Polls (vote only)~~ and ~~`m.room.pinned_events` view~~: phase 7.
- Location as a link.
- Custom emoji/sticker packs (MSC2545).
- ~~External editor for long messages (`$EDITOR`, like `ctrl+e`)~~: done in phase 6.

---

## 4. Screen layout (Draft C, chosen)

Reference: Draft C on the layout canvas (https://claude.ai/artifact/DYyiGTfQtUC8tsfsFHqvG3). It keeps SubTUI's rounded lipgloss boxes, colors and popups, in a four-column layout:

```
╭──╮╭──────────────────╮╭──────────────────────────────────────╮╭──────────────────────╮
│H ││ HOME             ││ #dev · Development talk          E2E ││ THREAD     esc close │
│W ││ all rooms · 3 un ││                                      ││ alice: pushed the... │
│M ││ > #dev        12 ││ ▓▓ alice 14:02                       ││                      │
│+ ││   alice        ● ││ ▓▓ pushed the sliding sync fix, ...  ││ bob 14:04            │
│  ││   #random     @2 ││    ↳ 4 replies in thread             ││ tests pass on synapse│
│  ││   Family       3 ││                                      ││                      │
│  ││   #general       ││ ▓▓ bob 14:03                         ││ carol 14:06          │
│  ││   bob            ││ ▓▓ on it                             ││ conduwuit too        │
│  ││                  ││    [+1 2]                            ││                      │
│  ││                  ││                                      ││                      │
│  ││                  ││                                      ││                      │
│  ││                  ││ ▓▓ alice is typing...                ││                      │
│  ││                  ││ ▓▓ > message #dev                    ││                      │
╰──╯╰──────────────────╯╰──────────────────────────────────────╯╰──────────────────────╯
```

- **Spaces rail** (fixed, ~6 cols): one box per space, initial letter, `H` = Home (all rooms). Selected space uses `highlight`. Unread dot on spaces with activity. `+` joins or creates a space.
- **Room list** (~20% width): header with the space name and unread summary. Cursor `>`, unread count right-aligned, `@n` in `highlight` for mentions, `●` / `○` presence for DMs. Sections (FAVOURITES, DIRECT, ROOMS, LOW PRIORITY, INVITES) when the space has enough rooms. `/`, from any pane except the composer, opens a live filter line at the top of this box. `ctrl+n` / `ctrl+b` cycle the filter mode (`Rooms`, `Messages`, `People`, `Directory`).
- **Timeline** (flex): room header (name, topic, encryption state, sync mode). Messages grouped by sender: a 2-line avatar, bold sender name in a hashed nick color, time, then the body. Thread summary line under thread roots, reactions under the message, inline image previews.
- **Composer** (at the bottom of the timeline box, without a border of its own): looks like the next message, with the own avatar, a status line (`REPLYING TO alice`, `EDITING`, `IN THREAD`, and who is typing) and the input.
- **Thread panel** (~25% width, right): opens with `t` on a thread root, closes with `esc`. The composer sends into the thread while the panel has focus. Hidden when closed: the timeline takes the space.
- **Overlays** (centered `popupStyle` over a dimmed background): verification (as in Draft C), help, emoji picker, confirm dialogs, room directory, create room, device list, recovery key.
- **Full-screen view** (like SubTUI's media player): room info and members.
- Focus moves with `tab` / `shift+tab`: rail, room list, timeline, composer, thread. The focused pane gets `activeBorderStyle`.
- **Narrow terminals**: below ~140 cols the thread panel replaces the timeline instead of sitting beside it. Below ~100 cols the spaces rail collapses into the room list header (`< Home >` selector). Below 50×24: SubTUI's "too small" screen.

---

## 5. File structure

Keeps SubTUI's layout: `main.go` at the root, everything else in `internal/`, one package per concern, `ui` as one package with files split by role.

```
.
├── main.go                      # flags, config, instance lock, tea.Program, start sync goroutine
├── go.mod / go.sum
├── flake.nix / flake.lock       # vendorHash checked by nix.yml
├── .goreleaser.yaml             # build tag goolm, CGO_ENABLED=0
├── .golangci.yaml              # build tag goolm for the linter
├── README.md / LICENSE
├── docs/screenshot.png
├── .github/
│   ├── workflows/{ci.yml,nix.yml,release.yml}
│   └── ISSUE_TEMPLATE/{bug_report.md,feature_request.md}
└── internal/
    ├── config/                  # was api/config.go in SubTUI; Matrix needs its own api package
    │   ├── config.go            # Config/ServerConfig structs, LoadConfig, SaveConfig, globals AppConfig/AppCredentials
    │   ├── config.toml          # embedded defaults
    │   ├── credentials.toml     # embedded defaults (homeserver, user_id, device_id, access_token)
    │   └── config_test.go
    │
    ├── matrix/                  # thin wrapper around mautrix, like SubTUI's api package
    │   ├── client.go            # NewClient, login (password/SSO/OAuth), logout, whoami
        │   ├── sync.go              # Syncer interface, picks sliding or v2, emits events on a channel
    │   ├── slidingsync.go       # MSC4186 client: lists, room subscriptions, extensions, pos handling
    │   ├── syncv2.go            # /sync v2 fallback through mautrix
    │   ├── crypto.go            # cryptohelper / OlmMachine setup, key backup, recovery key, SSSS
    │   ├── verification.go      # verificationhelper callbacks -> UI events (SAS, QR, cancel, done)
    │   ├── rooms.go             # join, leave, create, invite, tags, directory
    │   ├── messages.go          # send text/markdown, reply, edit, redact, react, read receipts, typing
    │   ├── media.go             # upload, download, thumbnails (authenticated media), encrypt/decrypt files
    │   ├── store.go             # SQLite: sync token, room state, timeline cache
    │   ├── types.go             # Room, Message, Member: flat structs the UI renders (no mautrix types in ui)
    │   └── *_test.go
    │
    ├── format/                  # pure functions, easy to test
    │   ├── markdown.go          # markdown -> HTML (goldmark), mention pills
    │   ├── html.go              # incoming formatted_body -> lipgloss-styled lines
    │   ├── wrap.go              # width-aware wrapping (go-runewidth)
    │   └── *_test.go
    │
    ├── mediacache/              # copy of SubTUI covercache, keyed by mxc:// URI
    │   ├── mediacache.go
    │   └── mediacache_test.go
    │
    ├── notify/                  # push rule evaluation + beeep (small; could live in ui if it stays small)
    │   └── notify.go
    │
    └── ui/
        ├── types.go             # focus*/view*/filter* consts, column definitions
        ├── model.go             # model struct + all tea.Msg types
        ├── init.go              # InitialModel, Init, login inputs
        ├── styles.go            # InitStyles, same style vars as SubTUI + nick palette, shield colors
        ├── update.go            # Update: switch on msg type, dispatch to handlers
        ├── update_keys.go       # global + per-focus key handling
        ├── update_messages.go   # handlers for sync events, results, errors
        ├── update_mouse.go      # bubblezone click handling (SubTUI kept this in update_messages.go)
        ├── cmds_matrix.go       # tea.Cmd wrappers around internal/matrix
        ├── view.go              # View, BaseView, spaces rail, room list, composer, thread panel, layout breakpoints
        ├── view_timeline.go     # timeline rendering (messages, replies, reactions, images)
        ├── view_popups.go       # emoji picker, confirm, directory, devices
        ├── view_verify.go       # verification popups: request, SAS emoji, QR, recovery key, result
        ├── view_roominfo.go     # full-screen room info / members
        ├── view_login.go        # login screen
        ├── help_overlay.go      # help popup, generated from the keybinds
        ├── modal.go             # popup frame and overlay shared by every popup
        ├── composer.go          # textarea, slash commands, tab completion
        └── *_test.go
```

**Style notes carried over from SubTUI**
- Global config vars (`config.AppConfig`) read straight from the UI, as SubTUI does with `api.AppConfig`.
- `keyMatches(key, config.AppConfig.Keybinds.X.Y)` for every binding. No hardcoded keys except `ctrl+c`.
- Every network call is a `func() tea.Msg` in `cmds_matrix.go` that returns `xxxResultMsg` or `errMsg`.
- Background producers (sync loop) call `p.Send(...)` from a goroutine, like the MPRIS and Discord integrations.
- Popups are drawn with `m.popup(...)` and put over the dimmed view with `m.overlay(...)`, both in `modal.go`.

**One deliberate change**: SubTUI's `update_keys.go` (2,171 lines) and `view.go` (1,746 lines) grew large. Split by feature from day one (`view_timeline.go`, `view_popups.go`, `composer.go`). Same package, same model, only smaller files.

---

## 6. Data flow

```
              ┌────────────────────────── goroutine ─────────────────────────┐
              │ matrix.Sync(ctx)  (sliding sync, or /sync v2 fallback)       │
              │   to-device / device lists ─► OlmMachine ─► verification     │
              │   timeline ─► decrypt (cryptohelper) ─► store.go             │
              │                 └─► convert to matrix.Message / matrix.Room  │
              │                 └─► p.Send(ui.SyncEventMsg{...})             │
              └──────────────────────────────────────────────────────────────┘
                                         │
                                         ▼
   tea.KeyMsg ──► update_keys.go ──► tea.Cmd (cmds_matrix.go) ──► matrix.* ──► xxxResultMsg
                                         │                                       │
                                         ▼                                       ▼
                                  update_messages.go  ◄───────────────────────────
                                         │
                                         ▼
                                      view*.go
```

- The `model` holds only what the screen needs: room list, the open room's timeline window, member cache for the open room, composer state.
- `internal/matrix` owns the source of truth (SQLite). The UI asks for a timeline slice when it opens a room or scrolls.
- No mautrix types cross into `ui`. `matrix/types.go` defines flat structs. This keeps view code testable and mirrors SubTUI's `api.Song` / `api.Album`.
- Local echo: a sent message appears at once with a pending marker. The real event replaces it via transaction ID.

---

## 7. Config

### `config.toml` (embedded, written on first run)

```toml
[app]
desktop_notifications = true
terminal_bell         = false
mouse_support         = false
send_read_receipts    = true
send_typing           = true
markdown              = true
timestamp_format      = '15:04'
download_dir          = ''     # Empty: ~/Downloads

[theme]
display_images  = true
display_avatars = true
# Format: ['Light Color', 'Dark Color']
subtle    = ['#D9DCCF', '#6B6B6BFF']
highlight = ['#874BFD', '#7D56F4']
special   = ['#43BF6D', '#73F59F']
filtered  = ['#A9A9A9', '#555555']
warning   = ['#D7A700', '#F5C542']
nick_colors = ['#E06C75', '#98C379', '#E5C07B', '#61AFEF', '#C678DD', '#56B6C2']

[cache]
  [cache.media]
  enabled     = true
  dir         = ''   # Empty: <user cache dir>/mxtui/media
  max_size_mb = 512

[keybinds]
  [keybinds.global]
  cycle_focus_next = ['tab']
  cycle_focus_prev = ['shift+tab']
  back             = ['esc']
  help             = ['?']
  quit             = ['q']
  hard_quit        = ['ctrl+c']

  [keybinds.navigation]
  up = ['k', 'up']
  down = ['j', 'down']
  top = ['gg']
  bottom = ['G']
  select = ['enter']
  go_page_up = ['pgup']
  go_page_down = ['pgdown']
  go_half_page_up = ['ctrl+u']
  go_half_page_down = ['ctrl+d']

  [keybinds.search]
  focus_search = ['/']
  filter_next  = ['ctrl+n']
  filter_prev  = ['ctrl+b']

  [keybinds.rooms]
  next_unread    = ['ctrl+a']
  next_highlight = ['ctrl+h']
  room_info      = ['I']
  join_room      = ['J']
  create_room    = ['C']
  leave_room     = ['L']
  toggle_favourite = ['f']
  mark_read      = ['M']
  toggle_low_priority = ['z']
  toggle_mute    = ['m']
  create_dm      = ['D']

  [keybinds.messages]
  compose        = ['i']
  reply          = ['R']
  edit           = ['e']
  delete         = ['d']
  react          = ['r']
  open_thread    = ['t']
  copy           = ['y']
  copy_link      = ['Y']
  open_media     = ['o']
  save_media     = ['s']
  toggle_selection = ['v']

  [keybinds.composer]
  send          = ['enter']
  newline       = ['alt+enter', 'shift+enter']
  complete      = ['tab']
  cancel        = ['esc']
  external_editor = ['ctrl+e']

  [keybinds.other]
  toggle_notifications = ['N']
  verify_session       = ['ctrl+v']
```

Final key choices are open (see section 11).

### `credentials.toml` (0600)

```toml
[account]
homeserver   = ''
user_id      = ''
device_id    = ''
access_token = ''
refresh_token = ''   # OAuth / MAS only

[security]
redact_credentials_in_logs = true
```

The crypto store passphrase (pickle key) lives here too, or in the OS keyring later.

### Local data
- `<user data dir>/mxtui/mxtui.db`: SQLite with the crypto store, sync token and room state.
- `<user cache dir>/mxtui/media/`: media cache.

---

## 8. Testing

Same approach as SubTUI: plain `go test`, table tests, no framework.

- `config`: defaults load, user overrides merge, missing keys get defaults.
- `format`: markdown to HTML, HTML to styled lines, wrapping with wide runes and emoji.
- `matrix`: event conversion (raw event JSON fixtures to `matrix.Message`), reply/edit/reaction aggregation, local echo replacement.
- `mediacache`: port SubTUI's covercache tests.
- `ui`: model-level tests like SubTUI's (`live_search_test.go`): send a msg, assert the resulting model state.
- Manual integration: a local Synapse or Conduwuit in Docker for login, sync, E2EE and verification. Add a `docker-compose.yml` under `dev/` in phase 1.

---

## 9. Build and release

- Copy SubTUI's goreleaser config. Add `flags: [-tags=goolm]` to builds. Package dependencies: none (no `mpv` equivalent), unless phase 0 forces libolm.
- `ldflags` set `main.version` and `main.commit`, as in SubTUI.
- The code, CI and releases live on GitHub, see `.github/workflows`. GoReleaser publishes archives and nfpm packages (deb/rpm/apk) there, and updates `mxtui` and `mxtui-bin` on the AUR; the Nix flake and the AUR package `mxtui-git` build from the repository. No Homebrew tap yet.
- Conventional commits.

---

## 10. Milestones

| # | Milestone | Done when |
|---|---|---|
| 0 | Skeleton | Static binary builds with goolm + pure-Go SQLite; empty layout renders; CI green |
| 1 | Read-only client | Password + OAuth login against matrix.org; sliding sync with v2 fallback; room list and timeline update live |
| 2 | Chat | Send, reply, edit, react, redact, typing, receipts, mentions completion |
| 3 | E2EE + verification | Encrypted DMs work both ways with Element; SAS and QR verification with Element (own devices and other users); recovery key; key backup restore |
| 4 | Rooms | Spaces, invites, join/create/leave, room info and members |
| 5 | Media | Inline mosaic images, upload/download, cache |
| 6 | Polish → v1.0 | Notifications, threads, search, help overlay, README with screenshots |

---

## 11. Open questions

1. ~~Name~~: decided, **MxTUI**.
2. ~~Auth on matrix.org~~: answered. mautrix v0.34 has OAuth 2.0 with dynamic client registration, device code grant and token refresh. No own `oauth.go`.
3. ~~Static binary~~: answered. `CGO_ENABLED=0 -tags goolm` with `modernc.org/sqlite` builds a static binary, and the mautrix crypto store migrates on it.
4. ~~Composer focus model~~: decided, **vim-like modes** (`i` / Enter on composer to type, `esc` to leave).
5. **Keybind conflicts.** SubTUI uses `R` for rating, `r` for radio, `f` for favourite. Reuse the letters for the closest Matrix meaning (as above) or pick new ones?
6. ~~Image protocol~~: decided, Bubble Tea detects it (kitty, Sixel, iTerm2) and falls back to half blocks. No setting.
7. ~~Secrets~~: decided, **`credentials.toml` (0600)** like SubTUI. Keyring maybe later.
8. **Sliding sync + E2EE.** Phase 0 spike: confirm we can drive mautrix's `OlmMachine` from sliding sync extensions (to-device, device lists, OTK counts). This is the riskiest integration in the plan.
9. ~~Layout~~: decided, **Draft C**.

---

## 12. Progress notes

**Phase 0 + 1 (2026-12-18)**
- Tested against the local dev stack (`dev/docker-compose.yml`: Tuwunel with its built-in OAuth server, Dex as SSO provider):
  - Login: password; OAuth device code (approve, token refresh, revoke on logout); SSO through Dex with the loopback redirect. `.well-known` discovery has a unit test (it needs HTTPS).
  - Sync: sliding sync and the `/sync` v2 fallback (`MXTUI_SYNC_V2=1`); room list, timeline, live updates, edits, redactions, back-pagination to room creation.
  - Restarts are incremental: rooms, the newest 100 messages per room and the sync tokens (`pos`, `to_device` since, v2 `next_batch`) live in `state.json` in the data dir, saved every 30 s and on quit. `M_UNKNOWN_POS` starts a new connection and keeps the `to_device` token.
  - Crypto plumbing: the mautrix Olm machine starts with sync (`crypto.db`, pure Go SQLite, encrypted with the pickle key). Sliding sync feeds it the `to_device` and `e2ee` extensions; v2 goes through the crypto helper. Tested with an encrypted message from a second account: the Olm and Megolm sessions arrived and the `to_device` token advanced. Decrypting and showing messages is phase 3.
  - Logout and a new login wipe `crypto.db` and `state.json`. A rejected token (`M_UNKNOWN_TOKEN`) stops sync and shows "session expired". Single-instance lock.
- OAuth client registration declares the `authorization_code` grant and a loopback redirect URI besides the device code grant: Tuwunel refuses clients without them. matrix.org (MAS) is still untested.
- Request bodies (OAuth tokens) only reach `mxtui.log` when `redact_credentials_in_logs = false`.
- Not in phases 0 and 1: mouse support, spaces rail content (shows Home only), composer (phase 2).

**Phase 4 (2026-12-25)**
- Tested against the local Tuwunel, with sliding sync: accept and decline invites, tags, mute, spaces, directory search and join, room, space and subspace creation, joining the rooms of a space, member list, remove, ban and unban, leave and forget. With the `/sync` v2 fallback, at 50x25: room list, sections, tags and popups.
- Not tested live: federated joins through `via` (the dev stack has one server).
- Space membership comes from the `m.space.child` state of joined spaces, including subspaces. `/hierarchy` is only used to browse a space (`J`). A second sliding sync list with a `room_types` filter brings in all spaces, so quiet ones still show in the rail.
- `state.json` has a version now. An older file keeps its rooms, but sync starts over once to fetch power levels, creators, tags and space children.
- Mute is an override push rule named after the room, as in other clients. The info view also shows "mentions only"; setting that is phase 6.
- Presence is one request per member (sliding sync has none), so it only shows in rooms of up to 30 members.
- Directory search on other servers came in phase 7.

**Phase 5 (2026-12-25)**
- Tested against the local Tuwunel, in plain and encrypted rooms: upload, preview, save and open of pictures, video and text files; avatars in the timeline, the room info view and beside the composer; the `/sync` v2 fallback; layouts down to 50x25.
- Bubble Tea draws the pictures (`View.Images`). The text holds a private marker character per line of a picture, and `View` turns those into positions, so pictures scroll and clip like text. Previews of encrypted pictures are scaled here, since the server cannot read them.
- The disk cache holds files as the server has them, so encrypted ones stay encrypted. `o` only opens types that are safe to show, judged by their content.
- Only unit tested: tampered files, huge pictures, and servers without authenticated media.
- An upload is read into memory as a whole.

**Phase 6 (2026-12-25)**
- Tested against the local Tuwunel: notices for mentions, invites and every level of the notifications popup, bell, unread and mention jumps, threads (summary, panel, replies, files), search for messages, people and rooms, presence, help, external editor and mouse.
- Notifications use `notify-send` or `osascript` instead of beeep. A click opens the chat: `notify-send` runs until the notification closes and prints the action (not on macOS). Push rules run in the client, because the server cannot see mentions in encrypted rooms; those are counted here too.
- `N` toggles notifications (`s` saves a file). A thread opens beside the room from 140 columns on, and in its place below that.
- The server searches plain rooms only. Encrypted rooms are searched in the messages loaded so far.
- Not tested: macOS notifications, keyword push rules, other homeservers than Tuwunel, federation.

**Phase 7 (2026-12-25)**
- Tested against the local Tuwunel with sliding sync: all fourteen features of section 13. With the `/sync` v2 fallback: the "New messages" line, links and jumps, pins, unread marks, upgraded rooms and the directory. In encrypted rooms: captions, pasted pictures, poll votes, and a new session that reads old messages after a key import.
- The server leaves out what an ignored user writes. When someone leaves the ignore list the buffers are dropped and the history loads anew.
- The "New messages" line needs a read receipt of our own, so a room that was never read has none.
- The pinned list loads the newest 50 pins. The count in the header is only known for rooms that were opened.
- The topic prompt has one line and flattens a longer topic; `/topic` keeps line breaks.
- Polls only work under their unstable names (`org.matrix.msc3381.*`), which clients use today.
- An upload whose caption fails to send gives the caption back as a draft, but the file must be picked again.
- Not tested: the real `wl-paste`, `xclip` and `osascript` (the live run used a stand-in), key files written by other clients, the directory of a remote server, joining an upgraded room over federation.

---

## 13. Phase 7: what daily use still lacks

Fourteen features in three batches. Each one is a commit with its tests, its README lines and its keys in `config.toml`. No new dependencies.

**Shared base**
- `Client.FetchMessage(room, event)`: one message by ID, from the buffer or the server, decrypted and with its last edit. Jumps and the pinned list use it.
- `ropJoin` popup: nothing joins a room without asking. Links and upgraded rooms use it.
- `stateVersion` 4: sync starts over once, to fetch the account data and room state that older state files lack.

**Batch 1: daily annoyances**

| # | Feature | Behaviour |
|---|---|---|
| 1 | Open links | `o` opens the link of the selected message in the browser, or a list to pick from when it has several. Only `http`, `https` and `mailto`. Links to rooms and messages open inside MxTUI, after asking when the room is not joined. Files keep priority. Links in a hidden spoiler do not show. |
| 2 | Go to the replied message | `O` selects the message that the selected one replies to, and loads history or opens its thread when needed. |
| 3 | "New messages" line | A line above the first message after our last read receipt. It is fixed when the room opens or the terminal loses the focus, and goes away when we send something. |
| 4 | Show polls | Question, answers, votes and the end of a poll (MSC3381, the unstable names that clients use). Undisclosed polls show counts only after the end. |
| 5 | Ignore users | `/ignore`, `/unignore`, and `g` in the member list, stored in `m.ignored_user_list`. Hides messages, reactions, typing, invites and notifications, also when the server still sends them. |

**Batch 2: room features**

| # | Feature | Behaviour |
|---|---|---|
| 6 | Pinned messages | `p` pins or unpins, `ctrl+p` lists them; `enter` in the list goes to the message. |
| 7 | Room upgrades | A room with `m.room.tombstone` is marked `moved`. Writing in it goes to the new room, after asking when it is not joined. |
| 8 | Room settings | In the room info view: `r` name, `t` topic, `p` role of a member, when the power level allows. Also `/roomname`. The power levels are read from the server and sent back with only that user changed. |
| 9 | Mark as unread | `U`, stored in `m.marked_unread`. Opening or reading the room clears it. |
| 10 | Report, delete with a reason | `!` reports a message to the server admins. The delete popup takes a reason with `r`; the reason shows in the timeline. |

**Batch 3: nice to have**

| # | Feature | Behaviour |
|---|---|---|
| 11 | Captions, pasted pictures | The upload prompt asks for a caption after the path. `alt+v` sends the picture on the clipboard, through `wl-paste`, `xclip` or `osascript`. |
| 12 | Vote in polls | `enter` on a poll opens it: pick one answer, or several when the poll allows. |
| 13 | Room key export and import | In the encryption popup: `e` export and `i` import, in the file format of the spec, so other clients read it. |
| 14 | Directory of other servers | `server:matrix.org words` in the directory search. |

**Decisions**
- Rows and popups follow the patterns that exist (`roomState`, `e2eeState`, `popup`); no new component layer.
- Text of other users goes through `clean`/`OneLine` before it shows.
- Every message that goes to an encrypted room goes through `sendRequest`, poll votes included.
- Left out: creating polls, upgrading rooms, room avatars, inviting by link.

**Testing**: unit tests per feature, then a review of the whole diff, then a run against the local Tuwunel with two accounts, in plain and encrypted rooms.

---

## 14. Phase 8: chat comforts

Six features, in this order. Each one is a commit with its tests, its README lines and its keys in `config.toml`. No new dependencies.

| # | Feature | Behaviour |
|---|---|---|
| 1 | Text commands | `/tableflip`, `/unflip` and `/lenny` work like `/shrug`, with optional text before the face. `/spoiler <text>` sends the text hidden. |
| 2 | Own avatar | `/avatar <path>` uploads a picture and sets it as the profile picture. Only images. The upload is not encrypted, because a profile picture is public. |
| 3 | Emoji suggestions | After `:` and two characters, a short list shows above the composer. `up` and `down` select, `tab` or `enter` inserts, `esc` closes the list and stays in the composer. Exact and prefix matches come first. |
| 4 | Who reacted | `W` on a message lists each reaction with the names of its senders. |
| 5 | Forward | `F` on a message opens a room picker with a filter. The copy has no reply, thread or mention data. Files are not uploaded again. Polls and state lines cannot be forwarded. |
| 6 | Create polls | `/poll Question? \| Answer \| Answer` sends a poll: one vote each, votes visible. It needs 2 to 20 answers. In the poll popup, the author can end the poll. |

**Decisions**
- Forwarding from an encrypted room to an unencrypted one asks first: the server can then read the message, and for a file it also gets the key.
- The emoji list appears in the composer only. `tab` completion elsewhere stays as it is.
- Poll options (several votes, hidden results) are left out until someone needs them.
- Poll creation leaves the v1 non-goals of section 1.

**Testing**: unit tests per feature, then a review of the whole diff, then a run against the local Tuwunel with two accounts, in plain and encrypted rooms. Check one forwarded message and one poll in Element.
