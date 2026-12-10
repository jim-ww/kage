<p align="center">
  <img src="assets/icon/plate/icon-plate-240.png" width="128" alt="kage">
</p>

<h1 align="center">kage</h1>

<p align="center">A terminal (TUI) XMPP client written in Go, built on <a href="https://charm.land/bubbletea/">Bubble Tea</a>.</p>

## Features

- Multi-account XMPP chat with a persistent background daemon (keeps you connected/notified while the TUI isn't running)
- End-to-end encryption: OMEMO (v1/v2) and GPG, selectable per chat
- Group chats (MUC): OMEMO-encrypted private groups, history from the room's archive, private messages, rooms bookmarked and kept in sync across your clients
- Encrypted local message history (SQLite, optional password-derived key)
- Voice/video calls (Jingle signaling, WebRTC via pion) and screen sharing
- File transfer/attachments, message editing, replies, reactions, read receipts
- Message Archive Management (MAM) history sync, carbons, chat states
- Mouse support, themeable UI (follows the terminal's colors by default, Tokyo Night as a preset), configurable keybinds
- System tray icon (badges unread messages, `[desktop] tray_mono = true` for the monochrome variant) and desktop notifications

## Install

Requires Go 1.26+.

```sh
go install github.com/jim-ww/kage@latest
```

Or try it with Nix:

```sh
nix run github:jim-ww/kage
```

Or add it to your flake inputs:

```nix
inputs.kage.url = "github:jim-ww/kage";
# environment.systemPackages = [ inputs.kage.packages.${system}.default ];
```

## Documentation

**[jim-ww.github.io/kage](https://jim-ww.github.io/kage/)**: getting started, encryption, group chats, calls, every key and every config option ([config.example.toml](config.example.toml) has them all too).

The site is built from the code: `go generate .` rewrites `docs/` and `config.example.toml` from `site/`, and `go test .` fails when they're out of date.

## Support the project

If kage is useful to you, consider a small donation.

**Monero (XMR)**

`83YGRqP8uHed6NeegZQeX9ccCxbzoRHHEEi7pTwk4aqdJZEVXXA6NWtetnsEM2v33zFBBt3Rp6DNhU9qhJEGPspU14yN8t7`

## License

GPL-3.0. Free to use, study, share, and modify — provided you keep the same freedoms for others.
