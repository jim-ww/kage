# Messages

Writing, replying, files, searching, and what deleting does.

## Writing

Type in the box at the bottom and send with [`enter`](https://jim-ww.github.io/kage/keys.html.md#select_send); `shift+enter` or `alt+enter` starts a new line. What you write in a chat stays there as a draft when you switch to another. [`ctrl+``](https://jim-ww.github.io/kage/keys.html.md#expand_input) gives the box more room, and [`ctrl+z`](https://jim-ww.github.io/kage/keys.html.md#undo) undoes a change.

Text is styled the way most XMPP clients do it: `*bold*`, `_italic_`, `~strikethrough~`, ``code``, and code blocks between ````` lines, highlighted when they name their language.

Links are sent without the parameters that only track who shared them, such as `utm_source`, `fbclid` or YouTube's `si`, and kage says when it removed any. To send one as it is, write it as ``code``; [`chats.strip_link_trackers_disabled`](https://jim-ww.github.io/kage/config.html.md#chats.strip_link_trackers_disabled) leaves them all alone.

## Acting on a message

With nothing typed, `↑` selects the last message, and moving on picks another. Then [`ctrl+r`](https://jim-ww.github.io/kage/keys.html.md#reply) replies to it, [`ctrl+t`](https://jim-ww.github.io/kage/keys.html.md#react) reacts with an emoji, [`ctrl+y`](https://jim-ww.github.io/kage/keys.html.md#yank) copies it and [`ctrl+i`](https://jim-ww.github.io/kage/keys.html.md#info) shows its details. Its menu (or a right-click) has every action.

[`ctrl+e`](https://jim-ww.github.io/kage/keys.html.md#edit) edits the selected message if it's yours, or else your last one; a message with attachments can't be edited. kage lets you edit any of your messages, but the correction is sent as a replacement that other clients apply as they see fit: many only accept a correction of the last message, and show a correction of an older one as a new message, or not at all.

## Files and pictures

[`ctrl+f`](https://jim-ww.github.io/kage/keys.html.md#attach_file) picks files to send, and [`ctrl+v`](https://jim-ww.github.io/kage/keys.html.md#paste) attaches the picture on your clipboard. Text on it is typed in, or attached as a text file if it's longer than 1000 bytes; [`ctrl+shift+v`](https://jim-ww.github.io/kage/keys.html.md#paste_text), or your terminal's own paste, types in long text too (up to 32 KiB, more becomes a file). A file is uploaded to your server, and the message carries its link.

In an encrypted chat, OMEMO or GPG alike, kage encrypts the file before uploading it, with a new key for every file. The key travels in the link, inside the encrypted message, so only the people who can read the message can open the file. Your server stores only the scrambled data, but sees the file's name and size. These links start with `aesgcm://`, which most OMEMO clients understand; a client that doesn't shows a link it can't open.

In a chat without encryption, the file is uploaded as it is, and anyone who gets hold of the link can download it.

Photos (JPEG, PNG and WebP) are sent without their metadata, which can say where and when they were taken: the picture itself, and your own copy, stay as they are. Other formats, such as HEIC photos and videos, go with theirs, and kage says so. [`media.strip_photo_metadata_disabled`](https://jim-ww.github.io/kage/config.html.md#media.strip_photo_metadata_disabled) sends photos unchanged.

A file can also go straight to a contact, without being uploaded: *Send a file directly* in the chat's menu (right-click it, or [`m`](https://jim-ww.github.io/kage/keys.html.md#chat_menu)), or the answer to kage asking when your server won't take a file. It goes to one of their devices online, and only once they accept it: straight to it where the two can connect, else through a relay (your server's TURN service), or as a last resort through both your servers. Nothing is stored on a server, and it's end-to-end encrypted, with a key sent over OMEMO to their devices you trust. When it can't be (none of their devices online takes files encrypted, or none is trusted), kage asks before sending it unencrypted, which the servers can read. A file sent to you this way shows in the chat, waiting: [`ctrl+o`](https://jim-ww.github.io/kage/keys.html.md#open) accepts it and saves it into your downloads directory, [`ctrl+shift+d`](https://jim-ww.github.io/kage/keys.html.md#delete) declines it, or cancels it while it comes. Its line says whether it's encrypted and, once it's going, how: *direct*, *relayed* or *in-band* (through the servers).

Pictures and videos people send are downloaded as they arrive and previewed in the chat; [`ctrl+o`](https://jim-ww.github.io/kage/keys.html.md#open) opens a message's attachments and links, and [`ctrl+s`](https://jim-ww.github.io/kage/keys.html.md#save) saves them. [[media]](https://jim-ww.github.io/kage/config.html.md#media) sets how large a file kage downloads by itself, or turns that off.

## Searching

[`ctrl+/`](https://jim-ww.github.io/kage/keys.html.md#search) searches all of the open chat's history kept on your computer, not just what's on screen, and can jump to a date.

## Deleting

kage never lets the network erase what's on your computer. When someone deletes a message they sent you, it shows as *deleted* in the chat, but its text and attachments are kept: the message's *Info* ([`ctrl+i`](https://jim-ww.github.io/kage/keys.html.md#info)) still shows them.

Deleting a message yourself ([`ctrl+shift+d`](https://jim-ww.github.io/kage/keys.html.md#delete)) works the same way:

- **Your own message:** kage marks it deleted here and sends a deletion request for it, which goes to everyone who got the message: your contact, or everyone in a group chat, and your other devices. It's only a request. Each client that receives it decides for itself whether to remove the message, mark it deleted, or ignore it, and nothing can take it back from someone who has already read or saved it.
- **Someone else's:** it's only marked deleted here; they keep theirs.
- **A message that never went out** (still waiting, or failed) is simply removed.

To really erase a deleted message from your computer, delete it again: its menu then says *Erase for good*. That can't be undone, and doesn't touch anyone else's copy, or your server's archive.
