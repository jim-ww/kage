https://xmpp.org/software/software-comparison/?app=Conversations&app=kage&app=Dino
## TODO
- option to slide down left panel up to length of avatars (as minimum)
- add global 'no emoji' config option, if not exists
- queued messages are at the end of their chat after a restart, but placed by time once its history was paged: settle on one

## XEP compliance
kage.doap (XEP-0453) is the record. Per XEP: read the current spec, list every MUST/SHOULD, check each against the code, put what's wrong here under the XEP, fix one commit at a time, then set its status, <xmpp:version> (the spec version audited) and note.
- XEP-0479 (Compliance Suites 2023), goal Advanced Client everywhere. Self-assessed against kage.doap:
  - Core: Advanced ✓
  - A/V Calling: Advanced ✓
  - IM: Advanced ✓ (bookmarks also go to private XML storage, XEP-0049, on servers without urn:xmpp:bookmarks:1#compat, footnote 54)
  - Mobile: Advanced ✓ (push, XEP-0357, is only required "on platforms that disallow long-lasting background connections" (footnote 63), and desktops don't)
  - Web: none. Core and Advanced need the same two things: a WebSocket (RFC 7395) or BOSH (XEP-0206) connection, and finding it with XEP-0156
- 0004 not done:
  - forms sent in messages (e.g. by bots) aren't shown
- 0077 not done:
  - a server asking more than a username and a password (email, CAPTCHA) can't be registered with; its instructions and URL are only shown in the error
- 0147 not done:
  - links opened from other apps aren't handled (see Features)
- 0153 not done:
  - room participants' vCard photos, and rooms' own (XEP-0486), aren't fetched
- 0234 not done:
  - requesting a file (§6.2), several files in one session, ranged transfers
- 0453 not done:
  - no screenshot (schema:screenshot): the site publishes none yet

## Features
- privacy: strip photo metadata (EXIF, XMP, GPS position) from JPEG, PNG and WebP before sending, by upload or direct transfer, keeping the orientation; say so for formats it can't be done for (HEIC, video)
- OMEMO fingerprints in xmpp: links (`omemo-sid-<device id>=<fingerprint>`, as in Conversations, Monal and monocles): copy our address with our devices' in it; opening a contact's offers to verify those devices, after asking whether the link came from them directly
- calls: relay-only option (only TURN candidates, `ICETransportPolicy`), so the other side doesn't see our IP address. Direct file transfers (`datachannel.go`) too. With no TURN server, refuse and say why, never fall back to direct
- per-account SOCKS5 proxy (Tor): the connection, DNS lookups (SRV included), uploads, downloads, link previews and avatars all go through it, nothing around it; when it's down the account stays offline. Calls and direct transfers only through a TURN relay over TCP, else off
- sign up on servers that ask for a CAPTCHA (XEP-0158, image as XEP-0231 data) or other fields: show the server's form (see 0077)
- privacy: remove tracking parameters (utm_*, fbclid, YouTube's si, ...) from links we send, saying so when it happens; can be turned off
- disappearing messages (XEP-0466, `urn:xmpp:ephemeral:0`): a timer per chat, and a default for new ones. Decide first whether a contact's timer deletes our copy: a retraction never does
- lock screen: a key, and optionally after some idle time, hides everything until the storage password is typed, in every attached TUI; the daemon stays connected, notifications don't show message text meanwhile
- ? wipe password: typed instead of the storage password, deletes local data (messages, keys, accounts) and starts as if never used. Needs the password to be asked for, not read from the keyring or `password_cmd`; saved attachments and exports need deciding
- fingerprints as words too, easier to read aloud, the hex one still shown for other clients; with clove's word list and encoding if the license fits, so the two can be compared
- security: sandbox (Landlock, seccomp) for what decodes other people's images and video, in a process of its own: the TUI itself opens files, runs gpg and saves attachments, so it can't be sealed whole
- ? post-quantum OMEMO (`urn:monocles:omemo-pq:1`, a proto-XEP: monocles, clove): needs support in omemo-go; wait for the spec to settle
- ? i2p: servers through the router's SOCKS proxy (comes with the per-account proxy); calls over it would only work between kage users, or with clove by its own protocol (`urn:clove:call:0`)
- auto adjust video/audio call quality on bad internet connection, while respecting/trying to go back to user preffered one?
- ? ui: add more clear mic/video
- security: should also encrypt saved attachments?
- OpenPGP: encrypt what we send to our own other keys too, those trusted: a client of ours with a key of its own can't read what's written in kage
- ? ui: the settings' App tab says it scrolls when only the taller Account tab does (Stack.overflows, 80x24)
- account logount option (that also cleans up OMEMO devices)
- file manager: add image preview (sixel with fallback to half blocks). toggleable
- ux: open chat composer (textbox) of message size (with limits)
- group chats: per-room notification setting (all / mentions / none)
- group chats: room avatars (vcard-temp avatar of the room)
- group chats: browse a server's public rooms (disco#items on its conference service) and search search.jabber.network
- group chats: open xmpp: links clicked elsewhere (x-scheme-handler/xmpp desktop entry, `kage open <uri>` handing it to the TUI)
- select & yank text in draft with mouse
- ? chat view: vim motions for textinput (visual/insert mode emulation)
- ? preview files text contents (in separate viewport?)
- ? XEP-0447 (experimental) for files sent through the server: name, size, type and hash next to the link, so they show before downloading and the file is checked. The upload (0363) and the x-oob link (0066) stay. With OMEMO they must be inside the encrypted part, so v2 only. Not for direct transfers: those have it all already, and it would need requesting a file (0234 §6.2)
