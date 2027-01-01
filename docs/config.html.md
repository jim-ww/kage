# Configuration

Everything you can set in config.toml.

kage reads `~/.config/kage/config.toml`, or the file given with `--config` or `$KAGE_CONFIG`, which has to exist (an empty one will do). It's a [TOML](https://toml.io) file. Every setting is optional, and one left out keeps the default shown here. kage never writes defaults into the file, so it stays a short list of what you changed.

Accounts are in the same file, an `[[accounts]]` table each. When you add or remove one in kage, or change its password or the storage password, kage may rewrite the file: your settings stay, comments don't. What kage remembers by itself, such as pinned chats and each account's status, is in `state.toml` next to it.

Settings are grouped in tables. A setting can be written under its table's header, or anywhere before the first header with the table in front:

```
debug = true
calls.video_quality = "high"

[ui]
mouse_disabled = true
scrollbar_disabled = true
```

[`config.example.toml`](https://github.com/jim-ww/kage/blob/main/config.example.toml) has every setting with its default, ready to uncomment. kage refuses to start on a setting it doesn't know, and says which.

## General

Settings outside any table, at the top of the file.

### `debug`

boolean · default `false`

Logs at debug level to <config dir>/kage/debug.log instead of warn. The --debug flag or the KAGE_DEBUG environment variable turn it on too.

### `keyring_disabled`

boolean · default `false`

Stops kage from ever reading passwords from the OS keyring.

### `proxy`

string

A SOCKS5 proxy everything kage does on the network goes through, for every account without one of its own: "socks5://127.0.0.1:9050" for Tor, or with a user name and password "socks5://user:password@host:port". Nothing goes around it: while it's down, kage is offline. Web links are copied rather than opened, as your browser would go around it, and so are only kinds of files opened that load nothing from the web. Setting or changing it has accounts online reconnect at once.

## [[accounts]]

An XMPP account; one table per account.

### `jid`

string

The account's address, like user@example.com.

### `alias`

string

A name shown in place of the JID.

### `password_cmd`

string

A shell command printing the password.

### `password`

string

The password itself, in plain text: prefer password_cmd or the keyring.

### `proxy`

string

The SOCKS5 proxy this account goes through instead of the one for all accounts, if there is one. Set for one account alone, the others connect without.

### `gpg_key_id`

string

Your own GPG key: messages in GPG chats are signed with it and encrypted to it too. Its fingerprint, or a key id or address that only one of your keys has. It needs a User ID xmpp: and your address.

### `gpg_peers`

table of strings

Maps contacts' JIDs to the one GPG key fingerprint to encrypt to, instead of the keys they announce. The primary key's id of 16 digits will do; with a shorter one, a subkey's or an address, their messages are still marked until you trust the key.

### `omemo_peers`

table of strings

Maps contacts' JIDs to the OMEMO version ("v1" or "v2") to use with them when a chat's version isn't picked.

### `status`

string

The presence the account comes online with: "" (online), "chat", "away", "xa" (extended away), "dnd" or "offline" (not connected at all). One picked in kage is kept in state.toml, and overrides this one.

## [ui]

How kage looks and reacts to the mouse.

### `mouse_disabled`

boolean · default `false`

Turns mouse support (clicks, scrolling) off.

### `hover_select_disabled`

boolean · default `false`

Stops hovering a message from selecting it, so only a click (or the keyboard) does.

### `scrollbar_disabled`

boolean · default `false`

Hides the scrollbars beside the messages and the chat list, giving their columns back.

### `icons_disabled`

boolean · default `false`

Shows plain-text tags in place of icons, for fonts without them.

### `show_encrypted_icon`

boolean · default `false`

Shows a lock next to encrypted messages.

### `time_layout`

string

A custom Go time layout for message timestamps; unset means the default bare "15:04" (dates are shown via a once-per-day divider line, not repeated on every message).

### `notice_duration`

integer · default `3`

How many seconds an in-app notice stays on screen.

### `edit_max_height`

integer · default `0`

Caps the message box's rows while editing a message; 0 is about half the chat pane.

### `transfer_progress_hidden`

array of strings

Leaves parts out of a file transfer's progress line: any of "bar", "percent", "speed" and "time_left".

### `file_picker_files_first`

boolean · default `false`

Lists files before directories in the file picker.

### `keyboard_layouts`

array of strings

Your keyboard layouts, as setxkbmap names them (["us", "ru"], "ru(phonetic)" for a variant). Key bindings work by key position on every layout, but terminals without the Kitty keyboard protocol (xterm, GNOME Terminal, Konsole, tmux) only say which character was typed, so kage looks it up in your layouts to find the key. Unset, they're asked of the desktop (sway, Hyprland, GNOME, KDE, X11).

### `contact_colors`

table of strings

Tints contacts' names in the chat list, by bare JID, as "#rgb" or "#rrggbb".

## [chats]

How chats behave.

### `open_last_chat_disabled`

boolean · default `false`

Stops reopening, on startup, the chat last opened in the account that opens first.

### `autofocus`

string

Selects and scrolls to new messages in the open chat as they arrive: "own" (yours), "others" (everyone else's) or "all". Unset, the chat only follows along if it's scrolled to the bottom.

### `auto_unhide_disabled`

boolean · default `false`

Keeps a hidden chat hidden when a message arrives.

### `chat_states_disabled`

boolean · default `false`

Stops telling contacts you're typing, or away from their chat (XEP-0085 chat states).

### `link_previews`

boolean · default `false`

Fetches the links in messages to show a card of the page (site, title, description, picture) under them. Off by default: fetching a link tells its host the message was read, and from where.

### `strip_link_trackers_disabled`

boolean · default `false`

Sends web links as you typed them. Otherwise the parameters in them that only tell who shared a link (utm_source, fbclid, YouTube's si and the like) are removed as you send, and kage says so. A link in `code` is left as it is.

### `history_page_size`

integer · default `60`

The number of messages loaded per chat at a time (when it opens, and each time older ones are loaded).

### `max_messages_per_chat`

integer · default `120`

Caps how many messages are kept in memory per chat.

## [media]

Pictures, videos and other attachments.

### `avatars_disabled`

boolean · default `false`

Leaves avatars out of the chat list and the account switcher. A chat's info screen and your own avatar's menu show them regardless.

### `avatars_animation_disabled`

boolean · default `false`

Shows animated (GIF) avatars' first frame only. Otherwise one plays where it's looked at: on the selected row of the chat list or the account switcher while it has focus, and on a chat's info screen and in the avatar menu when drawn with characters (drawn in sixel, those show it still, at full size).

### `previews_disabled`

boolean · default `false`

Stops drawing image and video attachments in the chat. Only downloaded attachments are ever previewed.

### `preview_height`

integer · default `10`

Caps a preview's height in rows. Drawn with characters, that's also its resolution (two pixels per row); a terminal showing sixel graphics draws it at full resolution.

### `previews_sixel_disabled`

boolean · default `false`

Draws previews and avatars with characters even in a terminal that shows sixel graphics. The chat list and the account switcher show avatars only in sixel: at the size of a row, characters can't draw a face.

### `round_avatars_disabled`

boolean · default `false`

Draws the chat list's and the account switcher's avatars square. Round is for those only, drawn in sixel: a chat's info screen and the avatar menu show the picture whole.

### `preview_names_shown`

boolean · default `false`

Keeps a previewed attachment's name line above its picture. Off by default: the picture is the attachment, and one with no preview yet still shows its name.

### `auto_download`

string · default `"contacts"`

Whose image and video attachments kage downloads as messages arrive (including those caught up on after being offline, never older history): "off"; "contacts", your own and your contacts', in a group chat too where it shows who a nick is; or "all", strangers' too. Downloading a link tells its server, which whoever sent it may run, your address and that you're online. Only public addresses are downloaded from, and your own server's, so a link can't reach anything else on your machine or network. Any attachment can still be downloaded from its message's menu.

### `http_avatars`

string · default `"contacts"`

Whose avatars kage fetches when they're only hosted on a web server rather than on their XMPP server (XEP-0084): "off"; "contacts", your own and your contacts'; or "all", strangers' too. Fetching one tells that server, which whoever set the avatar may run, your address and that you're online.

### `auto_download_max_mb`

integer · default `20`

The largest attachment auto-download fetches, in MiB.

### `strip_photo_metadata_disabled`

boolean · default `false`

Sends photos as they are. Otherwise JPEG, PNG and WebP ones go without what they say beyond the picture, such as where and when they were taken and with which camera, their quality untouched; kage tells you when it can't do that for a photo or video, as for HEIC and MP4. Your own copy isn't changed, and the file's name is sent as it is.

### `attachments_dir`

string

The directory downloaded attachments are kept in for viewing; unset means kage/attachments in the user cache directory ($XDG_CACHE_HOME on Linux). Files from end-to-end encrypted chats are kept there decrypted: kage takes group and other access off the default directory at startup, but leaves one set here as it is, so don't point it at a shared folder.

## [desktop]

Kage outside its window: notifications and the tray icon.

### `notifications_disabled`

boolean · default `false`

Turns desktop notifications for incoming messages off.

### `tray_mono`

boolean · default `false`

Uses the white tray icon, for panels that tint icons themselves.

### `terminal_cmd`

string

The terminal emulator to launch from the tray icon; unset means $TERMINAL, then xdg-terminal-exec, then the first common terminal found.

## [encryption]

End-to-end encryption.

### `default_mode`

string · default `"omemo-v1"`

A chat's encryption until one is picked for it: "omemo-v1", "omemo-v2", "gpg" or "none".

### `gpg_disabled`

boolean · default `false`

Turns GPG encryption off entirely: gpg is never run, and chats can't pick it.

### `trust`

string · default `"btbv"`

Decides which of a contact's OMEMO devices and GPG keys messages are encrypted for: "blind" trusts every one; "btbv" (blind trust before verification) trusts new ones until you verify one of the contact's, then waits for you to approve each new one; "manual" waits for you to approve every new one. The same goes for your own other OMEMO devices.

## [calls]

Voice and video calls.

### `relay`

string · default `"off"`

Who you connect to through a relay only, a TURN server, so that they don't learn your IP address: "off" for nobody; "strangers" for people who aren't your contacts; or "all". The relay does learn it, and adds some delay. With none, neither from your server nor in ice_servers, such a call isn't made or answered, and a file sent directly goes through the servers instead.

### `video_quality`

string · default `"medium"`

The quality of the video you send: "very_low", "low", "medium" or "high". Also picked from the call menu.

### `screen_recorder`

string · default `"gpu-screen-recorder"`

The program capturing the screen to share it: "gpu-screen-recorder" (encodes on the GPU) or "wf-recorder" (on the CPU).

### `video_args`

table of tables

Options for the capture programs, a table per program: wf_recorder, gpu_screen_recorder, camera_input (ffmpeg, before -i), camera (ffmpeg, the encoder) and vp8_transcode. Each flag = value replaces kage's value for that flag, or is added after kage's options; true passes a flag alone, false drops kage's. Flags holding key=value settings (wf-recorder's -p, gpu-screen-recorder's -ffmpeg-video-opts) take a table, merged per key. A value set here holds at every video quality. Flags the call depends on (output, codec, container, H.264 profile) are refused. E.g.:

```
[calls.video_args.camera_input]
"-input_format" = "mjpeg"
[calls.video_args.gpu_screen_recorder]
"-f" = 30
```

## [[ice_servers]]

A STUN or TURN server of your own that calls find their way to the other side through. Calls also use those your XMPP server offers (XEP-0215); this is for a server that offers none, or for using your own alongside them. Repeat the table for each server.

### `url`

string

The server's address: "stun:host:port", "stuns:host:port", "turn:host:port" or "turns:host:port", with "?transport=tcp" after a TURN server reached over TCP.

### `username`

string

The TURN server's user name.

### `password_cmd`

string

A shell command printing the TURN server's password, run as each call starts.

### `password`

string

The TURN server's password, in plain text: prefer password_cmd.

## [lock]

Locking kage, so that it shows nothing until the storage password is typed.

### `at_start`

boolean · default `false`

Has kage ask for the storage password each time you open it, unless another of its windows is open already. It takes a storage password.

### `after_minutes`

integer · default `0`

Locks kage by itself after that many minutes without a key pressed or the mouse moved in it, though not during a call; 0 never does. It takes a storage password.

## [storage]

The password the message history kept on this computer is encrypted under, one for every account. Without one, history is stored as is.

### `password_cmd`

string

A shell command printing the password.

### `password`

string

The password itself, in plain text: prefer password_cmd or the keyring.

## [theme]

The colors kage draws with. By default they're the terminal's own, its foreground, background and 16-color palette, so a terminal theme (base16, Stylix, ...) carries over. A preset replaces those, and each color overrides the preset's: a "#rrggbb" hex value, a terminal palette number ("0" to "15"), or empty for the terminal's own foreground or background.

```
[theme]
preset = "tokyonight"
border_a = "#ff9e64"
```

### `preset`

string · default `"terminal"`

The theme the other fields override: "terminal" (the default, the terminal's own colors) or "tokyonight".

| Color | Used for | terminal | tokyonight |
| --- | --- | --- | --- |
| `app_bg` | The background, also the text on accent-colored buttons. | — | `#1a1b26` |
| `panel_edge` | The account row's background. | — | `#292e42` |
| `them_fg` | The main text. | — | `#c0caf5` |
| `text_muted` | Secondary text: previews, hints, inactive items. | `7` | `#a9b1d6` |
| `time` | Message timestamps. | `8` | `#565f89` |
| `border_d` | Borders and separators, and buttons. | `8` | `#3b4261` |
| `border_a` | The focused or selected item's border, and titles. | `1` | `#f7768e` |
| `accent_cyan` | The accent: the cursor in menus, hovered items. | `6` | `#7dcfff` |
| `reply_fg` | Quoted replies, and directories in the file picker. | `6` | `#73daca` |
| `popup_danger` | Errors and destructive actions. | `1` | `#f7768e` |
| `filter_match` | The matched part of a filtered chat's name. | `3` | `#e0af68` |
| `nick_me` | Your name in chats. | `6` | `#7dcfff` |
| `nick_them` | Other people's names, and mentions of you. | `5` | `#bb9af7` |
| `status_fg` | The account row's text. | — | `#9ece6a` |
| `notice_bg` | The background of notices. | — | `#292e42` |
| `notice_fg` | The text of notices. | — | `#c0caf5` |

In the `terminal` preset, a number is a color of your terminal's palette, and — its own foreground or background.

## [keybinds]

Changes keys, by name. Every name, with its default, is on the [Keys](https://jim-ww.github.io/kage/keys.html.md) page.

```
[keybinds]
call_menu = "ctrl+g"
message_up = ["ctrl+k", "up"]
```
