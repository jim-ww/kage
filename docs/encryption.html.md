# Encryption

Who can read your messages, and how to choose.

Messages are end-to-end encrypted: your server and theirs pass them on but can't read them. Each chat has its own setting, picked on its page (click the chat's name at the top of the chat) under *Sent with*; new chats start with [`encryption.default_mode`](https://jim-ww.github.io/kage/config.html.md#encryption.default_mode).

## OMEMO

The default, and what most XMPP clients use (Conversations, Monal, Gajim, Dino, ...). Every device you use kage or another client on has its own key, and messages are encrypted for each of your contact's devices and each of your own, so they can be read wherever you're signed in.

OMEMO comes in two versions that don't understand each other: `omemo-v1`, which nearly every client speaks, and `omemo-v2`, newer and less common. Use v1 unless both of you have v2.

Your account's settings, under *This account's devices*, list the devices published for your account and removes old ones that no longer exist.

## Trusting devices

A contact's devices are published by their server, so someone who takes over their account, or the server itself, could add a device of their own and read what you send. Each device has a *fingerprint*, a long number derived from its key, which the device itself shows: comparing the two, in person or over another channel you trust, proves the device is theirs.

Each device is in one of four states:

| State | Gets your messages |
| --- | --- |
| verified | yes; you compared its fingerprint |
| trusted | yes |
| undecided | only if the trust setting lets it |
| blocked | never |

[`encryption.trust`](https://jim-ww.github.io/kage/config.html.md#encryption.trust) decides what happens to a new device, or one whose key changed:

- `blind`: it's trusted. Nothing to do, nothing checked.
- `btbv`, the default ("blind trust before verification", as in Conversations and Dino): trusted, until you verify one of that contact's devices. From then on, their new devices wait for you to approve them.
- `manual`: every new device waits for you.

The same goes for your own other devices, which get a copy of what you send too.

To see and change a contact's devices, open *Verify their devices* on their chat's page (click the chat's name at the top of the chat, or [`m`](https://jim-ww.github.io/kage/keys.html.md#chat_menu) in the chat list, then `i`); in a group chat, it's in a participant's menu. Your own are under *Verify your other devices* in your account's settings. Highlight a device to see its fingerprint, then press `v` to verify it, `t` to trust, `b` to block or `u` to undecide it, or pick it for a menu of the same. `w` shows fingerprints in words, easier to read to each other over the phone, and back in letters. Both of you need kage for that; other clients show the letters. What you decide counts for that contact only: should the same device turn up in someone else's list, it's a new one there.

Instead of comparing fingerprints, you can give a contact a link: *Copy your address with your keys* in your account's settings copies one with the keys of this device and of your others you verified. Conversations, Monal, monocles and others make such links too. When you get one, open it from a message, paste it where kage asks for a contact's address, or copy it and pick *Verify by copied link* on the contact's page; kage asks first, then verifies the devices whose key is the link's. A link proves only as much as the way it came: take it in person, or over another channel you trust, as whoever passes it on could put their own keys in it.

When a device waiting for approval is left out of a message, kage says so. If no device of the contact is trusted, the message isn't sent at all.

Messages from a device you blocked are hidden: the chat says one came, not what it said, and unblocking the device doesn't bring it back. Those from any other device are shown; while the device waits for your approval, they're marked *unconfirmed device*: someone else could have added it. Trust or verify the device and the mark goes.

A contact on OMEMO 2 can ask to get unencrypted messages instead; kage shows it in the chat, and holds back encrypted messages to them until you choose the chat's encryption again, in its settings: *none* to do as they ask, or an OMEMO one to go on encrypting.

If messages from or to a device can't be decrypted, the session with it may be broken. kage doesn't replace a session by itself when decrypting fails, as OMEMO asks clients not to. Highlight the device and press `r` (or pick *Reset session* from its menu) to build a new one; the device is told of it.

## GPG

Instead of OMEMO, a chat can use GPG: OpenPGP for XMPP (XEP-0373, XEP-0374), with your usual GPG keys. kage runs your system's `gpg`, so it uses your keyring and gpg-agent. The keys your contacts announce are kept apart, in a keyring of kage's own, unless your GnuPG is set to `use-keyboxd`, which has only one place for keys. Set your own key with [`accounts.gpg_key_id`](https://jim-ww.github.io/kage/config.html.md#accounts.gpg_key_id). Contacts' clients only accept it with a User ID of your address, which you add with `gpg --quick-add-uid KEY xmpp:you@example.org`. When the agent needs your passphrase, kage asks for it in the window.

Every message is signed with your key, and encrypted to every key your contact announces and to yours, so your other clients with that key can read it too, from your server's archive as well. Your contact's keys get messages by the same [`encryption.trust`](https://jim-ww.github.io/kage/config.html.md#encryption.trust) policy as OMEMO devices; [`accounts.gpg_peers`](https://jim-ww.github.io/kage/config.html.md#accounts.gpg_peers) pins one key instead. A message is shown only if it's signed by a key its sender announces, with a User ID of their address; while that key waits for your approval, it's marked *unconfirmed key*, until you trust or verify the key.

To see and change your contact's keys, open *Verify their OpenPGP keys* on their chat's page: `v` verifies the highlighted key once you've compared its fingerprint with your contact's, `t` trusts it, `b` blocks it, so it gets no messages and what it signs isn't shown, and `u` leaves it to the trust policy.

The key you set as your own counts as verified. Should another one be announced for your account, say by a client that made its own, what it signs is marked too, unless the policy is `blind`: someone else could have added it. Decide on it under *Verify your other OpenPGP keys* in your account's settings. What you write in kage isn't encrypted to it, but for notes to yourself, so use the same key in all your clients to read everything everywhere.

GPG has no forward secrecy: whoever gets hold of a key later can read everything sent to it. Few clients support it; it suits contacts who already use it. [`encryption.gpg_disabled`](https://jim-ww.github.io/kage/config.html.md#encryption.gpg_disabled) turns it off.

## None

Messages go as they are, readable by both servers. Some contacts' clients have no encryption at all; this is what's left for them.

## Your own copy

History is kept on your computer to show it without asking the server. It can be encrypted there too, under a password from [`storage.password_cmd`](https://jim-ww.github.io/kage/config.html.md#storage.password_cmd), [`storage.password`](https://jim-ww.github.io/kage/config.html.md#storage.password) or your keyring; change it in the settings, under *App*, *Storage password*. The new one goes to your keyring, or to [`storage.password`](https://jim-ww.github.io/kage/config.html.md#storage.password) without one, and a [`storage.password_cmd`](https://jim-ww.github.io/kage/config.html.md#storage.password_cmd) is removed, as it would still print the old one; a config.toml written by home-manager can't be changed this way. Without a password, history is stored as is. With one, what messages say is encrypted, links to the files they carry and quotes of the messages they answer included, and so are this device's OMEMO keys and sessions, with which anyone holding a copy of the database could pose as this device. Not encrypted: who you talk to and when, reactions, the names of files sent directly, and files once downloaded.

## Locking

[`ctrl+l`](https://jim-ww.github.io/kage/keys.html.md#lock), or *Lock kage* in the settings, under *App*, hides everything until you type the storage password, in every kage window and in those opened later, also after a restart. It takes a storage password, so set one first. [`lock.after_minutes`](https://jim-ww.github.io/kage/config.html.md#lock.after_minutes) locks it by itself when you've been away, and [`lock.at_start`](https://jim-ww.github.io/kage/config.html.md#lock.at_start) has it ask for the password each time you open it. kage stays connected meanwhile: messages arrive, and notifications only say that there are some, not from whom or what they say.

It keeps out someone at your keyboard, in kage. It isn't a barrier for someone using your account on the computer outside of kage, who can read the files and the keyring as you can: lock the whole session for that.

## Wipe password

For when someone makes you unlock kage. Set a second password in the settings, under *App*, *Wipe password*. Typed at the lock screen instead of the storage password (turn on [`lock.at_start`](https://jim-ww.github.io/kage/config.html.md#lock.at_start) for kage to always open with it), it erases what kage keeps on this computer, without asking, and closes kage as if it had crashed. Opened again, kage asks for an account, as on its first day.

Erased are the database with your history and OMEMO keys, config.toml and state.toml with your accounts and settings, the passwords kage put in your keyring, contacts' GPG keys, logs, and downloaded attachments and avatars, those kept in [`media.attachments_dir`](https://jim-ww.github.io/kage/config.html.md#media.attachments_dir) included. Files are overwritten before they're removed. Where config.toml is a link, into a dotfiles repository or the Nix store, only the link is removed.

What it can't reach:

- files you saved elsewhere, `kage export` backups, and your own GPG keys;
- what your server and contacts have: your account and its message archive stay as they are, and this device stays in your OMEMO device list;
- old blocks an SSD, or a file system with snapshots such as Btrfs, may hold on to for a while. Full disk encryption covers that, as does the storage password for the messages themselves, if nobody gets it.
