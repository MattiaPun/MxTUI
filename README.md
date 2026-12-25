# MxTUI

A lightweight, keyboard-first [Matrix](https://matrix.org) client for the terminal, built with Go and Bubble Tea. It shares its look and keybinding style with [SubTUI](https://github.com/MattiaPun/SubTUI).

> Early development. Login, chat, end-to-end encryption, rooms and spaces work today. Media comes next (see [PLAN.md](PLAN.md)).

## Features

- Password login, OAuth 2.0 login with a device code for servers that use Matrix Authentication Service (such as matrix.org), and SSO login through the browser.
- Sliding sync (MSC4186) for fast startup on large accounts, with `/sync` v2 as a fallback.
- Room list sorted by activity, with unread and mention counts, in sections for invites, favourites, direct chats and low priority.
- Spaces in a rail on the left. Join by address, search the room directory, or browse the rooms of a space.
- Create rooms, spaces and direct chats. Room info with the member list, roles and presence; invite, remove and ban when your power level allows.
- Timeline grouped by sender, with replies, edits, reactions, redactions, membership changes and read receipts. Scroll up to load older history.
- Composer with Markdown, slash commands, tab completion and typing notifications. Reply, edit, react and delete from the keyboard.
- End-to-end encryption: cross-signing set up on first login, emoji (SAS) verification of your sessions and other users, a recovery key, server-side key backup, and trust shields on messages.
- Vim-style keys, all remappable. Themeable colors.
- One static binary, no system libraries needed.

## Install

```sh
go install -tags goolm github.com/MattiaPun/MxTUI@latest
```

Or build from source:

```sh
CGO_ENABLED=0 go build -tags goolm -o mxtui .
```

## Usage

```sh
mxtui            # start
mxtui -c <dir>   # use another config folder (or set MXTUI_CONFIG)
mxtui -debug     # write a log to mxtui.log
mxtui -v         # print the version
```

On first start, enter your user ID (`@you:example.org`) and password. The homeserver is found from the user ID; fill it in only if discovery fails. Press `ctrl+t` to switch to OAuth login (open the link shown on any device and enter the code) or to SSO login (the browser opens and returns to MxTUI on this machine).

Only one instance can run at a time, because two processes sharing one encryption store would corrupt it.

## Keys

| Key | Action |
|---|---|
| `j` / `k` | Move down / up (select a message in the timeline) |
| `gg` / `G` | Top / bottom |
| `ctrl+u` / `ctrl+d` | Half page up / down |
| `enter` | Open room |
| `/` | Filter the room list (`enter` keeps the filter, `esc` clears it) |
| `[` / `]` | Previous / next space (or select one in the rail) |
| `J` | Join by address, search public rooms, or browse the selected space |
| `C` / `D` | Create a room or space / start a direct chat |
| `I` | Room info and members |
| `f` / `z` | Favourite / low priority on or off |
| `m` / `M` | Mute on or off / mark as read |
| `L` | Leave the room (or the space selected in the rail) |
| `i` | Write a message |
| `R` / `e` | Reply to / edit the selected message |
| `r` | React (pick `1`-`9` or type an emoji or `:shortcode:`; again removes it) |
| `d` | Delete the selected message |
| `v` | Select a range of messages |
| `y` / `Y` | Copy the message text / a matrix.to link |
| `tab` / `shift+tab` | Switch pane |
| `esc` | Leave the composer, end the selection, back to the room list |
| `ctrl+v` | Encryption: verify this session, recovery key, sessions |
| `ctrl+l` | Log out |
| `?` | Help |
| `q` / `ctrl+c` | Quit |

`enter` on an invite asks to join or decline. The room info view lists its own keys at the bottom: `i` invite, and on the selected member `d` direct chat, `v` verify, `x` remove, `b` ban or unban.

In the composer `enter` sends, `alt+enter` adds a line, `tab` completes `/commands`, `@users`, `#rooms` and `:emoji:`, and `esc` goes back (and cancels a reply or edit). Messages are Markdown; `@user:server` becomes a mention.

| Command | Action |
|---|---|
| `/me <action>` | Send an emote |
| `/shrug [text]` | Send ¯\\\_(ツ)\_/¯ |
| `/plain <text>` | Send without Markdown |
| `/html <html>` | Send raw HTML |
| `/react <emoji>` | React to the selected message |
| `/join <#alias or !id>` | Join a room |
| `/leave` | Leave the room |
| `/invite <@user>` | Invite a user |
| `/dm <@user>` | Open the direct chat with a user, or start one |
| `/nick <name>` | Set your display name |
| `/topic <text>` | Set the room topic |

Start a message with `//` to send a leading slash. Copying uses `xclip`, `xsel` or `wl-copy` when present, otherwise the terminal's clipboard (OSC 52).

## Encryption

On first login MxTUI sets up cross-signing and shows a recovery key once. Press `c` to copy it and keep it safe. On a new session, a popup offers to verify it with another session or to unlock it with the recovery key or passphrase; both restore old messages from the key backup.

Press `ctrl+v` for the encryption popup:

| Key | Action |
|---|---|
| `v` | Verify this session with another of your sessions |
| `r` | Enter the recovery key or passphrase |
| `u` | Verify another user (in the open direct chat, or by user ID; also `v` in the member list) |
| `d` | Sessions: `j`/`k` select, then `r` rename, `v` verify with the selected session only, `x` sign out |
| `n` | Reset: new cross-signing keys, recovery key and key backup |

Accounts that log in with OAuth (Matrix Authentication Service, as on matrix.org) approve a reset in the browser: MxTUI opens the approval page (`c` copies the link), and `enter` continues once you approved. Signing out another session opens its page on the server's account page the same way.

Verification requests open a popup from any screen: `y` accept, `s` compare emoji, `c` show a QR code for the other device to scan, `y`/`n` emoji match or not, `esc` cancel. With `desktop_notifications` on, they also show a desktop notification (through `notify-send` on Linux, `osascript` on macOS). Messages show `✓` from verified sessions and a warning from unverified ones. When a verified user adds an unverified session or changes keys, a warning popup asks you to confirm.

## Configuration

Config files live in `~/.config/mxtui`:

- `config.toml`: app settings, theme and keybinds. Missing keys are filled in with defaults on start.
- `credentials.toml` (mode 0600): homeserver, user ID, device ID and access token. The password is never stored.

## Development

A local [Tuwunel](https://github.com/matrix-construct/tuwunel) homeserver for testing, with [Dex](https://dexidp.io) as SSO provider (Linux, host networking):

```sh
docker compose -f dev/docker-compose.yml up -d
```

Use `http://localhost:8008` as homeserver. Register users with the registration token `mxtui-dev`.

- Password and OAuth login (device code) use the Tuwunel account; the approval page is at the link MxTUI shows.
- SSO logs in through Dex as `carol@example.org` / `pw-carol-123`.
- Set `MXTUI_SYNC_V2=1` to test the `/sync` v2 fallback.

Local state lives in `~/.local/share/mxtui` (`crypto.db`, `state.json`); logout removes it. `state.json` (mode 0600) also caches the newest decrypted messages of each room, so the timeline shows at once after a restart.

```sh
go test -tags goolm ./...
golangci-lint run
```

## License

MIT
