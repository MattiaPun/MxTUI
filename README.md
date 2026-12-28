# MxTUI

A lightweight, keyboard-first [Matrix](https://matrix.org) client for the terminal, built with Go and Bubble Tea. It shares its look and keybinding style with [SubTUI](https://github.com/MattiaPun/SubTUI).

![MxTUI with a room, a picture and an open thread](docs/screenshot.png)

> Early development. All planned features work (see [PLAN.md](PLAN.md)), but so far MxTUI has only been tested on Linux against a local Tuwunel server. Reports from other homeservers and from macOS and FreeBSD are welcome in the [issues](https://github.com/MattiaPun/MxTUI/issues).

Questions, ideas or just want to talk? Join the Matrix space: [#mxtui:punjwani.pm](https://matrix.to/#/#mxtui:punjwani.pm).

## Features

- Password login, OAuth 2.0 login with a device code for servers that use Matrix Authentication Service (such as matrix.org), and SSO login through the browser.
- Sliding sync (MSC4186) for fast startup on large accounts, with `/sync` v2 as a fallback.
- Room list sorted by activity, with unread and mention counts, in sections for invites, favourites, direct chats and low priority.
- Spaces in a rail on the left. Join by address, search the room directory, or browse the rooms of a space.
- Upgraded rooms show as `moved`: writing in one takes you to the room that replaced it.
- Create rooms, spaces and direct chats. Room info with the member list, roles and presence; change the name, topic and roles, invite, remove and ban when your power level allows.
- Timeline grouped by sender, with replies, edits, reactions, redactions, membership changes and read receipts. A line marks where the new messages start. Scroll up to load older history.
- Threads in a panel beside the room (or in its place on narrow terminals), with a summary on the first message.
- Pinned messages in a list, to go to or unpin.
- Pictures and avatars right in the timeline, in full quality in terminals that can show pictures, and with colored half blocks in the others. Send, save and open files, also in encrypted rooms.
- Formatted messages: code blocks, quotes, lists, links and spoilers. Links open in the browser, links to rooms and messages in MxTUI.
- Polls: see the votes, vote, create them with `/poll` and end your own. When a poll hides the votes, they show after its end.
- Desktop notifications with the avatar of the sender, and a terminal bell, that follow your push rules, with a level per room. A click on a notification opens the chat. Presence of your direct chats.
- Search for messages, people and public rooms.
- Composer with Markdown, slash commands, tab completion and typing notifications. Reply, edit, react and delete from the keyboard.
- End-to-end encryption: cross-signing set up on first login, emoji (SAS) verification of your sessions and other users, a recovery key, server-side key backup, and trust shields on messages.
- Vim-style keys, all remappable. Optional mouse support. Themeable colors.
- One static binary, no system libraries needed.

## Install

On Arch Linux, from the AUR:

```sh
yay -S mxtui
```

[`mxtui`](https://aur.archlinux.org/packages/mxtui) builds the latest release, [`mxtui-bin`](https://aur.archlinux.org/packages/mxtui-bin) installs it ready-built, and [`mxtui-git`](https://aur.archlinux.org/packages/mxtui-git) builds the latest commit.

Or download an archive for Linux, macOS or FreeBSD (amd64 or arm64), or a `.deb`, `.rpm` or `.apk` package, from the [releases page](https://github.com/MattiaPun/MxTUI/releases), and check it against `checksums.txt`:

```sh
sha256sum --check --ignore-missing checksums.txt
tar -xzf MxTUI_linux_amd64.tar.gz mxtui
./mxtui -v
```

With Nix flakes:

```sh
nix run github:MattiaPun/MxTUI
```

Or build it from source with Go 1.27 or newer:

```sh
git clone https://github.com/MattiaPun/MxTUI.git
cd MxTUI
CGO_ENABLED=0 go build -tags goolm -o mxtui .
```

`go install -tags goolm github.com/MattiaPun/MxTUI@latest` works too, but names the binary `MxTUI`. The `goolm` tag is required: it selects the encryption library in pure Go.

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
| `pgup` / `pgdown` | Page up / down |
| `enter` | Open a room. In the timeline: show or hide a spoiler, vote in a poll, or open a file or thread |
| `/` | Search: filter the room list, from any pane except the composer (`enter` keeps the filter, `esc` clears it) |
| `ctrl+n` / `ctrl+b` | While filtering: search messages, people or the room directory instead |
| `ctrl+a` / `ctrl+h` | Next unread room / next room that mentions you |
| `[` / `]` | Previous / next space (or select one in the rail) |
| `J` | Join by address, search public rooms, or browse the selected space |
| `C` / `D` | Create a room or space / start a direct chat |
| `I` | Room info and members |
| `f` / `z` | Favourite / low priority on or off |
| `m` / `M` | Mute on or off / mark as read |
| `U` | Mark as unread, until you open the room |
| `n` | Notifications of the room: default, all messages, mentions only or muted |
| `L` | Leave the room (or the space selected in the rail) |
| `i` | Write a message |
| `R` / `e` | Reply to / edit the selected message |
| `r` | React (pick `1`-`9` or type an emoji or `:shortcode:`; again removes it) |
| `W` | Who reacted: each reaction of the selected message with the names |
| `F` | Forward the selected message to another room (type to filter). Polls and state lines cannot be forwarded |
| `x` | In the popup of your own poll: press twice to end it |
| `d` | Delete the selected message (`r` in the popup adds a reason that everyone sees) |
| `!` | Report the selected message to the admins of your server |
| `t` | Open the thread of the selected message, or start one |
| `O` | Go to the message that the selected one replies to |
| `o` | Open the file or link of the selected message (with several links, pick one) |
| `s` | Save the file of the selected message |
| `u` | Send a file (`tab` completes the path), with a caption if you like |
| `alt+v` | Send the picture on the clipboard, also from the composer (there `ctrl+v` too) |
| `v` | Select a range of messages |
| `y` / `Y` | Copy the message text / a matrix.to link |
| `p` / `ctrl+p` | Pin or unpin the selected message / list the pinned messages |
| `tab` / `shift+tab` | Switch pane |
| `esc` | Leave the composer, end the selection, close the thread, close the room |
| `N` | Notifications on or off until you quit |
| `P` | Show yourself as online, away or offline |
| `ctrl+v` | Encryption: verify this session, recovery key, sessions |
| `ctrl+l` | Log out |
| `?` | Help |
| `q` / `ctrl+c` | Quit |

In the room list, a dot shows the presence of the other person in a direct chat: green `●` online, yellow `●` away, `○` offline. No dot means that the server does not say. On the right are the unread count, `@` and a number for mentions, or `•` for a room marked as unread.

`enter` on an invite asks to join or decline. The room info view lists its own keys at the bottom: `i` invite, and on the selected member `d` direct chat, `v` verify, `g` ignore or stop that, `p` role, `x` remove, `b` ban or unban. `r` changes the name of the room and `t` its topic. Keys that your power level does not allow are left out.

A forwarded message is a copy of the newest version, without reply, thread or mentions. Files are not uploaded again. From an encrypted room to an unencrypted one you are asked first: the server can then read the message, and for a file it also gets the key.

In the composer `enter` sends, `alt+enter` adds a line (so does `shift+enter` in terminals with the kitty keyboard protocol), `tab` completes `/commands`, `@users`, `#rooms` and `:emoji:` and switches pane after any other text (`shift+tab` always does), `ctrl+e` opens the text in `$VISUAL` or `$EDITOR`, `:name:` turns into its emoji as you type it, `ctrl+z` undoes (also that), after `:` and two characters a list of matching emoji opens (`up`/`down` select, `tab` or `enter` inserts, `esc` closes it), `ctrl+backspace` deletes a word, and `esc` goes back (and cancels a reply or edit). Every room and thread keeps its own draft until you quit, and a message that could not be sent comes back as a draft. Messages are Markdown; `@user:server` becomes a mention.

| Command | Action |
|---|---|
| `/me <action>` | Send an emote |
| `/shrug [text]` | Send ¯\\\_(ツ)\_/¯ |
| `/tableflip [text]` | Send (╯°□°)╯︵ ┻━┻ |
| `/unflip [text]` | Send ┬─┬ノ( º \_ ºノ) |
| `/lenny [text]` | Send ( ͡° ͜ʖ ͡°) |
| `/poll Question? \| Answer \| Answer` | Start a poll: one vote each, votes visible, 2 to 20 answers. In the popup of your own poll, `x` twice ends it |
| `/spoiler <text>` | Send hidden text, as written. Simple clients and notifications show only `[spoiler]` |
| `/plain <text>` | Send without Markdown |
| `/html <html>` | Send raw HTML |
| `/upload <path>` | Send a file |
| `/react <emoji>` | React to the selected message |
| `/join <#alias or !id>` | Join a room |
| `/leave` | Leave the room |
| `/invite <@user>` | Invite a user |
| `/dm <@user>` | Open the direct chat with a user, or start one |
| `/ignore [@user]` | Hide everything a user writes, on all your clients. Without a user: show who you ignore |
| `/unignore <@user>` | Stop ignoring a user |
| `/nick <name>` | Set your display name |
| `/avatar <path>` | Set your profile picture. Images only. The upload is not encrypted, because a profile picture is public |
| `/topic <text>` | Set the room topic |
| `/roomname <name>` | Set the room name |

Start a message with `//` to send a leading slash. Copying uses `xclip`, `xsel` or `wl-copy` when present, otherwise the terminal's clipboard (OSC 52).

## Media

Pictures show a preview in the timeline. `s` saves a file to `download_dir` (`~/Downloads` when empty) and never replaces an existing one. `o` hands pictures, video, audio, PDF and plain text to `xdg-open` (`open` on macOS), judged by the content and not by the name; save other files first. Files opened this way are deleted at the next start.

After the path, `u` asks for a caption: Markdown and mentions work, and `enter` alone sends the file without one. If the upload fails, the caption comes back as a draft. `alt+v` (or `ctrl+v` in the composer) sends a picture you copied, and needs `wl-paste` (Wayland) or `xclip` (X11) on Linux.

Files you send to an encrypted room are encrypted before the upload, their name included. Previews go into a disk cache as the server stores them, so encrypted pictures stay encrypted there.

MxTUI asks the terminal how it can show pictures. They are sharp with kitty graphics (kitty, Ghostty), Sixel (such as foot) and iTerm2 images (iTerm2, WezTerm). Terminals without any of these, such as Alacritty, show colored half blocks. Inside tmux, sharp pictures may need `set -g allow-passthrough on`.

## Notifications

Notifications show the room, the sender with their avatar, and the message. They use `notify-send` (libnotify 0.7.10 or newer) on Linux and FreeBSD, and `osascript` on macOS.

On Linux and FreeBSD, a click opens the chat, or the thread, in MxTUI. The notification daemon must support actions; in mako a left click does this by default. MxTUI cannot bring its terminal window to the front. On macOS notifications have no avatar and a click does not open the chat.

`N` turns notifications off until you quit, `n` sets the level of a room, and `desktop_notifications` in the config turns them off for good.

## Search

Press `/` anywhere outside the composer, then `ctrl+n` until the title says `< Messages >`, type words and press `enter`. `up` and `down` select a result, `enter` opens it. Servers cannot search encrypted rooms: for those, MxTUI looks through the messages it has loaded.

The directory, here and with `J`, lists the public rooms of your own server. Start with `server:matrix.org` to ask another one, as in `server:matrix.org rust`.

## Encryption

On first login MxTUI sets up cross-signing and makes a recovery key, which it shows once. Press `c` to copy it and keep it safe. On a new session, the popup offers to verify it with another session or to unlock it with the recovery key or passphrase; both restore old messages from the key backup.

Nothing about encryption opens by itself, so a key meant for a room cannot answer it: the header says what waits, such as a new recovery key or a verification request, and `ctrl+v` opens it. With nothing waiting, `ctrl+v` opens the encryption popup:

| Key | Action |
|---|---|
| `v` | Verify this session with another of your sessions |
| `r` | Enter the recovery key or passphrase |
| `u` | Verify another user (in the open direct chat, or by user ID; also `v` in the member list) |
| `d` | Sessions: `j`/`k` select, then `r` rename, `v` verify with the selected session only, `x` sign out |
| `n` | Reset: new cross-signing keys, recovery key and key backup |
| `e` | Export the room keys to a new file, encrypted with a passphrase you choose |
| `i` | Import room keys from a file that MxTUI or another Matrix client exported |

The key file opens every encrypted message this session can read, so pick a strong passphrase and keep the file safe. An import unlocks the messages at once and adds the keys to the key backup.

Accounts that log in with OAuth (Matrix Authentication Service, as on matrix.org) approve a reset in the browser: MxTUI opens the approval page (`c` copies the link), and `enter` continues once you approved. Signing out another session opens its page on the server's account page the same way.

In a verification request: `y` accept, `s` compare emoji, `c` show a QR code for the other device to scan, `y`/`n` emoji match or not, `esc` cancel. With `desktop_notifications` on, requests also show a desktop notification (through `notify-send` on Linux, `osascript` on macOS). Messages show `✓` from verified sessions and a warning from unverified ones. When a verified user adds an unverified session or changes keys, a warning waits for you to confirm it.

## Configuration

Config files live in `~/.config/mxtui`:

- `config.toml`: app settings, theme and keybinds. Missing keys are filled in with defaults on start. Some useful ones:
  - `[app]`: `desktop_notifications`, `terminal_bell`, `mouse_support`, `send_read_receipts`, `send_typing`, `timestamp_format`, `date_format`, `download_dir`, `presence` (state at start).
  - `[theme]`: `display_images`, `display_avatars`, and the colors, with `nick_colors` for the names.
  - `[cache.media]`: `enabled`, `dir` and `max_size_mb` of the media cache.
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

Local state lives in `~/.local/share/mxtui` (`crypto.db`, `state.json`); logout removes it. `state.json` (mode 0600) also caches the newest decrypted messages of each room, so the timeline shows at once after a restart. Previews are in `~/.cache/mxtui`; logout empties that too.

```sh
go test -tags goolm ./...
golangci-lint run
```

GitHub Actions runs the workflows in [.github/workflows](.github/workflows):

- `ci.yml` checks the formatting, lints, tests and builds every target, on pull requests and on `main`.
- `nix.yml` builds the flake when the Go modules change. When it fails with a hash mismatch, put the hash after `got:` into `vendorHash` in `flake.nix`.
- `release.yml` publishes a release with GoReleaser when a version tag is pushed, and updates `mxtui` and `mxtui-bin` on the AUR (with the SSH key in the repo secret `AUR_KEY`):

```sh
git tag v0.1.0
git push origin v0.1.0
```

## License

MIT
