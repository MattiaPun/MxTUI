# MxTUI

A lightweight, keyboard-first [Matrix](https://matrix.org) client for the terminal, built with Go and Bubble Tea. It shares its look and keybinding style with [SubTUI](https://github.com/MattiaPun/SubTUI).

> Early development. Reading works today: login, room list and timeline. Sending, end-to-end encryption and verification come next (see [PLAN.md](PLAN.md)).

## Features

- Password login, OAuth 2.0 login with a device code for servers that use Matrix Authentication Service (such as matrix.org), and SSO login through the browser.
- Sliding sync (MSC4186) for fast startup on large accounts, with `/sync` v2 as a fallback.
- Room list sorted by activity, with unread and mention counts.
- Timeline grouped by sender, with edits, redactions and membership changes. Scroll up to load older history.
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
| `j` / `k` | Move down / up (scroll in the timeline) |
| `gg` / `G` | Top / bottom |
| `ctrl+u` / `ctrl+d` | Half page up / down |
| `enter` | Open room |
| `tab` / `shift+tab` | Switch pane |
| `esc` | Back to the room list |
| `ctrl+l` | Log out |
| `?` | Help |
| `q` / `ctrl+c` | Quit |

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

Local state lives in `~/.local/share/mxtui` (`crypto.db`, `state.json`); logout removes it.

```sh
go test -tags goolm ./...
golangci-lint run
```

## License

MIT
