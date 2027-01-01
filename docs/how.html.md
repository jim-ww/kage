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
| Your contacts' GPG keys | `~/.config/kage/contacts.kbx` |
| Logs | `~/.config/kage/debug.log` |
| Downloaded attachments | `~/.cache/kage/attachments` (see [`media.attachments_dir`](https://jim-ww.github.io/kage/config.html.md#media.attachments_dir)) |

With `$XDG_CONFIG_HOME` set, that folder takes the place of `~/.config`. A `config.toml` in `~/.config/kage` is still read if there's none there.

[`kage export`](https://jim-ww.github.io/kage/cli.html.md#kage-export) saves your message history to a file, and [`kage import`](https://jim-ww.github.io/kage/cli.html.md#kage-import) loads it back, on this computer or another.

## Going through a proxy, or Tor

[`proxy`](https://jim-ww.github.io/kage/config.html.md#proxy) sends all that kage does on the network through a SOCKS5 proxy, for every account; [`accounts.proxy`](https://jim-ww.github.io/kage/config.html.md#accounts.proxy) is one account's own. For Tor running on this computer:

```
proxy = "socks5://127.0.0.1:9050"
```

Nothing goes around it: connecting, looking up names, registering, files, link previews and avatars. While the proxy is down, kage is offline; it never connects directly instead. Set it before adding an account, and that goes through it too. A change takes effect within seconds: accounts online leave their connection and come back through the proxy, and a call or a file on its way ends.

- Each account comes to the proxy with a made-up user name of its own, unless you gave one, which has Tor use a different circuit for each.
- Your server is found by asking Quad9's DNS servers, or Cloudflare's, over an encrypted connection through the proxy; they see the server's name, but not your address. `.onion` and `.i2p` servers aren't looked up.
- Calls, and files sent directly, need a relay (TURN server) that takes TCP, which the proxy can carry. Without one, calls aren't made or answered, and files go through your servers.
- Web links are copied instead of opened, as your browser would go around the proxy. Pictures, videos, sound, plain text and PDFs still open in their programs; other files you can save. What you do with a link or a file outside kage is up to you, and so are the commands you put in config.toml.

## XMPP, briefly

Your account lives on a server, and its address, a *JID*, looks like an email address: `name@server`. You talk to people on any server. Contacts are kept on your server, so every client you use sees the same ones; so is recent history, which kage fetches from the server's archive, so messages sent while kage wasn't running still arrive.

XMPP grows through extensions, called XEPs. Servers and clients each support some of them; when something doesn't work with a contact, it's often because their client or server lacks the extension it needs.

The [XMPP Standards Foundation](https://xmpp.org/) keeps the protocol and its extensions, and lists other clients and servers.

## Getting an account

If you don't run a server yourself, pick a provider: a server that gives out accounts, most of them free. [XMPP Providers](https://providers.xmpp.net/) lists public ones and rates them on what matters for a client like kage: the extensions they support, how long they keep files and history, where they are, and how you sign up.

Sign-up works one of two ways:

- **From kage.** Some providers let clients create accounts directly. In kage's add-account form, switch to registering with `ctrl+r`, type the address you want (`name@provider`) and a password, and you're in. If the server asks for more, such as a CAPTCHA or an email address, kage shows its form; `ctrl+o` opens the CAPTCHA in your image viewer, where it's easier to read than in a terminal without sixel graphics.
- **On the provider's website.** Many have turned that off to keep out spam, and ask you to sign up on their site, sometimes with an invitation. kage offers to open it where the server says where it is. Do that, then sign in with the new address and password in kage.

Your address stays tied to the provider, so choose one you expect to last. You can talk to anyone on any other server either way.
