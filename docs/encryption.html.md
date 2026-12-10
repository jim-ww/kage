# Encryption

Who can read your messages, and how to choose.

Messages are end-to-end encrypted: your server and theirs pass them on but can't read them. Each chat has its own setting, picked from its menu under *Encryption*; new chats start with [`encryption.default_mode`](https://jim-ww.github.io/kage/config.html.md#encryption.default_mode).

## OMEMO

The default, and what most XMPP clients use (Conversations, Monal, Gajim, Dino, ...). Every device you use kage or another client on has its own key, and messages are encrypted for each of your contact's devices and each of your own, so they can be read wherever you're signed in.

OMEMO comes in two versions that don't understand each other: `omemo-v1`, which nearly every client speaks, and `omemo-v2`, newer and less common. Use v1 unless both of you have v2.

Your account's menu, under *OMEMO devices*, lists the devices published for your account and removes old ones that no longer exist.

> kage trusts every device a contact publishes, without asking you to check its fingerprint. Someone who takes over their account, or their server, could add a device of their own.

## GPG

Instead of OMEMO, a chat can use GPG (XEP-0373), with your usual GPG keys. kage runs your system's `gpg`, so it uses your keyring and gpg-agent. Set your own key with [`accounts.gpg_key_id`](https://jim-ww.github.io/kage/config.html.md#accounts.gpg_key_id); your contact's is found from what they publish, or set with [`accounts.gpg_peers`](https://jim-ww.github.io/kage/config.html.md#accounts.gpg_peers). When the agent needs your passphrase, kage asks for it in the window.

GPG encrypts for one key, not per device, and few clients support it; it suits contacts who already use it. [`encryption.gpg_disabled`](https://jim-ww.github.io/kage/config.html.md#encryption.gpg_disabled) turns it off.

## None

Messages go as they are, readable by both servers. Some contacts' clients have no encryption at all; this is what's left for them.

## Your own copy

History is kept on your computer to show it without asking the server. It can be encrypted there too, under a password from [`storage.password_cmd`](https://jim-ww.github.io/kage/config.html.md#storage.password_cmd), [`storage.password`](https://jim-ww.github.io/kage/config.html.md#storage.password) or your keyring; change it from your account's menu, under *Storage password*. Without a password, history is stored as is.
