# How it works

What runs when, where your data is kept, and a little about XMPP.

## Two parts: a service and a window

kage is two programs in one binary.

The **background service** does the actual work: it keeps your accounts connected, receives and decrypts messages, stores history, places calls, shows the tray icon and sends notifications. Only one runs per user, and it keeps running when you close kage, so you stay reachable and notified.

The **window**, what you see when you run `kage`, only shows things and passes on what you do. It starts the service if it isn't running, and talks to it over a socket only you can open. You can open several windows at once, in different terminals: they all show the same chats, and what you do in one shows up in the others.

Clicking the tray icon opens a window in a terminal (see [`desktop.terminal_cmd`](https://jim-ww.github.io/kage/config.html.md#desktop.terminal_cmd)); its menu stops the service. From the command line, [`kage daemon status`](https://jim-ww.github.io/kage/cli.html.md#kage-daemon-status), [`kage daemon stop`](https://jim-ww.github.io/kage/cli.html.md#kage-daemon-stop) and [`kage daemon start`](https://jim-ww.github.io/kage/cli.html.md#kage-daemon-start) do the same.

> A change to the config file takes effect in the next window you open. To be sure the service has taken every change too, restart it: [`kage daemon stop`](https://jim-ww.github.io/kage/cli.html.md#kage-daemon-stop), then run `kage`.

## Where things are kept

| What | Where |
| --- | --- |
| Configuration | `~/.config/kage/config.toml`, or the file given with `--config` or `$KAGE_CONFIG` |
| What kage remembers itself: the last open chat, the chat list's width, pinned and hidden chats | `state.toml`, next to the configuration |
| Message history, encryption keys | `~/.config/kage/kage.db` |
| Logs | `~/.config/kage/debug.log` |
| Downloaded attachments | `~/.cache/kage/attachments` (see [`media.attachments_dir`](https://jim-ww.github.io/kage/config.html.md#media.attachments_dir)) |

[`kage export`](https://jim-ww.github.io/kage/cli.html.md#kage-export) saves your message history to a file, and [`kage import`](https://jim-ww.github.io/kage/cli.html.md#kage-import) loads it back, on this computer or another.

## XMPP, briefly

Your account lives on a server, and its address, a *JID*, looks like an email address: `name@server`. You talk to people on any server. Contacts are kept on your server, so every client you use sees the same ones; so is recent history, which kage fetches from the server's archive, so messages sent while kage wasn't running still arrive.

XMPP grows through extensions, called XEPs. Servers and clients each support some of them; when something doesn't work with a contact, it's often because their client or server lacks the extension it needs.
