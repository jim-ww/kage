# Getting started

Add your account, learn the few keys that matter, and start a chat.

## Add an account

Run `kage`. The first time, it opens a form to add an account: sign in to one you have, or register a new one on a server that allows it. No account yet? See [Getting an account](https://jim-ww.github.io/kage/how.html.md#getting-an-account). kage saves it to the [config file](https://jim-ww.github.io/kage/config.html.md), and the password to your system's keyring when there is one, so this happens once.

You can also write the account into the config file yourself before starting:

```
[[accounts]]
jid = "you@example.com"
password_cmd = "pass show xmpp/you"
```

kage gets each password from the first of these that's set: [`accounts.password_cmd`](https://jim-ww.github.io/kage/config.html.md#accounts.password_cmd), a command printing it (for a password manager); [`accounts.password`](https://jim-ww.github.io/kage/config.html.md#accounts.password), written in the file; or your system's keyring, under the service `kage` and the account's JID. To change it, pick *Change password* in the account's settings: it's changed on the server, then where kage found it. One from [`accounts.password_cmd`](https://jim-ww.github.io/kage/config.html.md#accounts.password_cmd) is replaced by the keyring, or by [`accounts.password`](https://jim-ww.github.io/kage/config.html.md#accounts.password) without one, as the command would still print the old one. *Remove from kage, keeping history*, in the same place, also removes the password from your keyring. *Delete account from server* deletes the account on its server for good, then removes it from kage; history kept on your computer stays.

Your account's name, top left, opens the account switcher: every account with its status and unread messages, and *Add account* at the end. Move to one and press [`enter`](https://jim-ww.github.io/kage/keys.html.md#select_send), or click it; [`esc`](https://jim-ww.github.io/kage/keys.html.md#back) closes the switcher. When other accounts have unread messages, their number shows on the switcher's arrow. The dot before the name is your status: click it to change it. While an account isn't connected, a line under its name says why.

## Find your way around

The screen has the list of chats on the left and the open chat on the right, with your accounts on top. A handful of keys do most things:

| Key | Does |
| --- | --- |
| [`tab`](https://jim-ww.github.io/kage/keys.html.md#switch) | move to the next pane |
| `↑` `↓` or `k` `j` | move up and down a list |
| [`enter`](https://jim-ww.github.io/kage/keys.html.md#select_send) | open what's selected, or send your message |
| [`esc`](https://jim-ww.github.io/kage/keys.html.md#back) | go back |
| [`ctrl+h`](https://jim-ww.github.io/kage/keys.html.md#help) | show every key |

> **Vim users:** the keys will feel familiar. In lists, `j`/`k` move, `g`/`G` jump to the top and bottom, [`l`](https://jim-ww.github.io/kage/keys.html.md#chat_open) opens a chat and `/` filters. In a chat, [`ctrl+j`](https://jim-ww.github.io/kage/keys.html.md#message_down)/[`ctrl+k`](https://jim-ww.github.io/kage/keys.html.md#message_up) move between messages and [`ctrl+d`](https://jim-ww.github.io/kage/keys.html.md#half_page_down)/[`ctrl+u`](https://jim-ww.github.io/kage/keys.html.md#half_page_up) by half a page. These are only keys, not a modal editor: no motions or counts.

In a chat, `↑` with nothing typed selects the last message; keep moving to pick another, and act on it with a letter: reply, edit, react, copy, open what it links to.

Settings are behind *⚙ Settings*, the last row of the sidebar, under *+ New chat*; each row shows its key ([`ctrl+a`](https://jim-ww.github.io/kage/keys.html.md#account_menu) for the settings, from anywhere). They're in two tabs: *Account*, for one account, the one in use to begin with; with several, its first row picks another, without leaving the chat you're in (status, avatar, profile, contacts, its devices, password, removing it), and *App*, for what's kage's (adding accounts, the storage password, audio devices). Each row shows what's set now; one ending in › opens what changes it, others take effect at once or ask first.

Clicking a chat's name at the top of the chat opens its page: who they are, their profile, and the chat's settings (name, notifications, pin, encryption and their devices, blocking).

Everything else is in menus. Each thing has one: a chat ([`m`](https://jim-ww.github.io/kage/keys.html.md#chat_menu) in the list), a message, a call ([`ctrl+g`](https://jim-ww.github.io/kage/keys.html.md#call_menu)). Every item in a menu shows the letter that picks it.

The mouse works too: click to select or open, right-click for a thing's menu, scroll to move through history. Hints at the bottom of the screen show the keys for what you're looking at. See [Keys](https://jim-ww.github.io/kage/keys.html.md) for the full list, and how to change them.

## Start a chat

Add someone from *+ New chat*, at the foot of the chat list ([`n`](https://jim-ww.github.io/kage/keys.html.md#new_chat)), then *Add a contact*: give their address (like `friend@example.org`) and they'll be asked to accept you. Their chat appears in the list; open it and write.

When someone asks to see whether you're online, their chat says so; answer from its menu ([`m`](https://jim-ww.github.io/kage/keys.html.md#chat_menu) in the chat list) or its settings: *Let them see your status*, which also asks for theirs, or *Don't let them see your status*. Someone you added yourself is let in without asking.

A chat's page shows what the contact says about themselves in their profile: name, email, links; pick one to copy it. Yours is under *Profile* in your account's settings; anyone can read it.

To join a group chat, see [Group chats](https://jim-ww.github.io/kage/groups.html.md).

## Close it

[`q`](https://jim-ww.github.io/kage/keys.html.md#quit) closes kage's window. Your accounts stay connected in the background, so messages still arrive and notify you; open `kage` again to read them. See [How it works](https://jim-ww.github.io/kage/how.html.md) for why, and how to stop it.
