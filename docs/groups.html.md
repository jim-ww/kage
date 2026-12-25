# Group chats

Joining, creating and using rooms.

Group chats, or rooms, live on a server's conference service and have an address of their own, like `room@conference.example.org`.

## Join or create one

From *+ New chat*, at the foot of the chat list ([`n`](https://jim-ww.github.io/kage/keys.html.md#new_chat)): *Join a group chat* takes a room's address (or an `xmpp:` link) and the name to show in it; *Create a group chat* creates one on your server. Rooms you're in are saved as bookmarks on your server, so your other clients join them too, and kage rejoins them whenever it connects.

An invitation asks whether to join. Answering no to one sent through the room tells whoever sent it that you declined; `esc` leaves it unanswered.

## Inside a room

The room's menu ([`m`](https://jim-ww.github.io/kage/keys.html.md#chat_menu) in the chat list) has its participants, your name in it, its subject, invitations and settings, and, where you may only read along, a request to the moderators to let you speak (a moderator is asked whether to let them), and registering with it, which makes you a member if the room takes it. Its owners and admins find its members there too: who's an owner, admin or member, and who's banned, to add, change or remove (an admin only members and bans). An owner can also destroy the room there, which takes everyone out of it. A participant's menu starts a private chat with them.

Type `@` and the start of a name to mention someone; `tab` completes it.

## Encryption

A room can only be encrypted with OMEMO when everyone in it can see who everyone else is: a private room, open to its members only. kage asks each room what kind it is and encrypts when it can; in a public room, messages go unencrypted, as in any client. Once a room has been private, only you can turn its encryption off: should it stop being private, kage holds your messages to it back until you choose *none* as its encryption, in its menu.
