https://xmpp.org/software/software-comparison/?app=Conversations&app=kage&app=Dino

## Bugs
- ~~cant accept direct file transfer after one failure "interrupted", even though, for sender appears normal, as if waiting for client to accept~~ the receiver's daemon restarted and forgot the offer; the sender now fails an unanswered offer once that device goes offline. confirm in real use
- ~~chat list: presense popup covers open modals (from inside per-chat context menu) (and doesnt hide)~~
- ~~chat: send/receive file chat status (progress bar) covering chat inputbox badly~~
- ~~yes/no modal didnt accept capslocked 'Y'~~
- ~~group invite auto-accepts invitation? the one seen came from a build without group chats; current builds ask ("Join group chat?"). close if not seen again~~
- ~~xmpp/: about 55 Lock calls without defer. survivePanic (client.go) recovers a panic, but one between Lock and Unlock leaves the mutex held and the daemon hangs later~~ the three that ran parsing under a lock now defer; the rest only assign or index maps
- ~~on nixos rebuild, call hangs or something. or one of clients dies. calls end 30 s after losing the connection (armRecoveryDeadline): needs which side hangs, and whose daemon restarted~~
- in-call video resets selected quality. likely fixed: congestion control's estimate starts at 1 Mbit/s, so 2 s into video the link adapter took it for a struggling link and dropped medium/high to very low; it now waits while the estimate climbs. confirm in a real call
- ~~groups: cannot leave~~
- ~~non-admin participants cannot leave?~~

## Optimization
- client takes too long to open chat? even when daemon is warm
- optimization speed up cursor message selection in chat and for scrolling
- lags on big window scale

## Refactor
- live tests share the alice/bob devtest accounts, so `go test -tags integration ./...` is flaky two ways: packages run in parallel and fight over the same roster/archive, and MAM paging tests depend on an archive that grows every run. give each test its own throwaway accounts (see newThrowawayAccount) or reset devtest/prosody/data per run. also, bob's offline messages pile up, so a fresh login can take >10s to see anything. done: filetransfer_live_test.go
- update mellium lib: https://codeberg.org/mellium/xmpp/releases/tag/v0.23.0

## Release notes
- going back to a release before attachment links and quotes were sealed at rest (1d629c8) shows them as base64: export the history with `kage export` before downgrading
- going back to a release before storage data keys were wrapped by the password (0262d09) can't open an encrypted history: export it with `kage export` before downgrading
- going back to a release before OMEMO keys were sealed at rest can't use this device's OMEMO identity while storage encryption is on: turn it off (Storage password, empty) before downgrading

## XEP compliance
kage.doap (XEP-0453) is the record. Per XEP: read the current spec, list every MUST/SHOULD, check each against the code, put what's wrong here under the XEP, fix one commit at a time, then set its status, <xmpp:version> (the spec version audited) and note.
- XEP-0479 (Compliance Suites 2023), goal Advanced Client everywhere. Self-assessed against kage.doap:
  - Core: Advanced ✓
  - A/V Calling: Advanced ✓
  - IM: Advanced ✓ (bookmarks also go to private XML storage, XEP-0049, on servers without urn:xmpp:bookmarks:1#compat, footnote 54)
  - Mobile: Advanced ✓ (push, XEP-0357, is only required "on platforms that disallow long-lasting background connections" (footnote 63), and desktops don't)
  - Web: none. Core and Advanced need the same two things: a WebSocket (RFC 7395) or BOSH (XEP-0206) connection, and finding it with XEP-0156
- 0004 not done:
  - a room setting's <desc/> and <required/> aren't shown
  - forms sent in messages (e.g. by bots) aren't shown
- 0077 not done:
  - a server asking more than a username and a password (email, CAPTCHA) can't be registered with; its instructions and URL are only shown in the error
  - changing the password when the server answers with a form (§3.3.2)
  - errors with only an old-style code attribute show no reason when changing the password or deleting the account (mellium decodes those; registration maps the code, XEP-0086)
- 0147 not done:
  - links opened from other apps aren't handled (see Features)
  - actions other than join (message with a body, subscribe, ...) aren't acted on: the address is used, the rest ignored
- 0153 not done:
  - room participants' vCard photos, and rooms' own (XEP-0486), aren't fetched
- 0234 not done:
  - requesting a file (§6.2), several files in one session, ranged transfers
- 0453 not done:
  - no screenshot (schema:screenshot): the site publishes none yet
- 0393 not done:
  - directives are hidden, though the spec recommends showing them (§6.2)
  - a reply from a client that sends proper fallback markup still loses a leading quote of its own text
- noted for later audits:
  - 0384: device list publishes don't use publish-options
  - 0166: a session-initiate's initiator and a session-accept's responder are our bare JID, not the full one

## Features
- auto adjust video/audio call quality on bad internet connection
- add more clear mic/video
- should also encrypt saved attachments?
- archive contact chats? integrate that together with existing 'hide' feature? e.g. hidden == archived
- account logount option (that also cleans up OMEMO devices)
- add image preview for file manager? same way we have avatars
- ux: open chat composer (textbox) of message size (with limits)
- group chats, admin: moderation - retract others' messages (XEP-0425)
- group chats: per-room notification setting (all / mentions / none)
- group chats: room avatars (vcard-temp avatar of the room)
- group chats: browse a server's public rooms (disco#items on its conference service) and search search.jabber.network
- group chats: open xmpp: links clicked elsewhere (x-scheme-handler/xmpp desktop entry, `kage open <uri>` handing it to the TUI)
- select & yank text in draft with mouse
- chat view: vim motions for textinput (visual/insert mode emulation)
- preview files text contents (in separate viewport?)
