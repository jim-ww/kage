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

## Deleted messages

kage never lets the network erase what's on your computer. When someone deletes a message they sent you, it shows as *deleted* in the chat, but its text and attachments are kept: the message's *Info* ([`ctrl+i`](https://jim-ww.github.io/kage/keys.html.md#info)) still shows them.

Deleting a message yourself ([`ctrl+shift+d`](https://jim-ww.github.io/kage/keys.html.md#delete)) works the same way:

- **Your own message:** kage asks the other side to delete it too, and marks it deleted here. Whether it disappears from their screen is up to their client; it can't be taken back from someone who has already read or saved it.
- **Someone else's:** it's only marked deleted here; they keep theirs.
- **A message that never went out** (still waiting, or failed) is simply removed.

To really erase a deleted message from your computer, delete it again: its menu then says *Erase for good*. That can't be undone, and doesn't touch anyone else's copy, or your server's archive.

## XMPP, briefly

Your account lives on a server, and its address, a *JID*, looks like an email address: `name@server`. You talk to people on any server. Contacts are kept on your server, so every client you use sees the same ones; so is recent history, which kage fetches from the server's archive, so messages sent while kage wasn't running still arrive.

XMPP grows through extensions, called XEPs. Servers and clients each support some of them; when something doesn't work with a contact, it's often because their client or server lacks the extension it needs.

The [XMPP Standards Foundation](https://xmpp.org/) keeps the protocol and its extensions, and lists other clients and servers.

## Getting an account

If you don't run a server yourself, pick a provider: a server that gives out accounts, most of them free. [XMPP Providers](https://providers.xmpp.net/) lists public ones and rates them on what matters for a client like kage: the extensions they support, how long they keep files and history, where they are, and how you sign up.

Sign-up works one of two ways:

- **From kage.** Some providers let clients create accounts directly. In kage's add-account form, switch to registering with `ctrl+r`, type the address you want (`name@provider`) and a password, and you're in.
- **On the provider's website.** Many have turned that off to keep out spam, and ask you to sign up on their site, sometimes with an invitation or a captcha. Do that, then sign in with the new address and password in kage.

Your address stays tied to the provider, so choose one you expect to last. You can talk to anyone on any other server either way.
