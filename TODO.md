https://xmpp.org/software/software-comparison/?app=Conversations&app=kage&app=Dino

## Bugs
- ~~group invite auto-accepts invitation? the one seen came from a build without group chats; current builds ask ("Join group chat?"). close if not seen again~~
- xmpp/: about 55 Lock calls without defer. survivePanic (client.go) recovers a panic, but one between Lock and Unlock leaves the mutex held and the daemon hangs later
- ~~on nixos rebuild, call hangs or something. or one of clients dies. calls end 30 s after losing the connection (armRecoveryDeadline): needs which side hangs, and whose daemon restarted~~
- in-call video resets selected quality
- groups: cannot leave
- non-admin participants cannot leave?
- auto-download: one setting off / contacts / all instead of auto_download_disabled
- a reply to a message outside the loaded page can't be clicked to jump to it
- a reply to an older message sent while scrolled down shows no quote above it until something else redraws
- some file replies quote the raw aesgcm:// URL instead of the file name
- tray icon sometimes missing or shown as a generic icon at start? unconfirmed
- check the TUI opens fast on big histories

## Optimization
- client takes too long to open chat? even when daemon is warm
- optimization speed up cursor message selection in chat and for scrolling
- lags on big window scale

## Refactor
- live tests share the alice/bob devtest accounts, so `go test -tags integration ./...` is flaky two ways: packages run in parallel and fight over the same roster/archive, and MAM paging tests depend on an archive that grows every run. give each test its own throwaway accounts (see newThrowawayAccount) or reset devtest/prosody/data per run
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
  - IM: not even Core yet. For Core, finish 0045's occupant use cases (§7, required by footnote 46): registering (§7.10), requesting voice (§7.13), declining a mediated invitation (§7.8.2). For Advanced, also write bookmarks to private XML storage (XEP-0049) on servers without urn:xmpp:bookmarks:1#compat (footnote 54), and finish 0198
  - Mobile: Core once 0198 is finished (its resend after a failed resume). Advanced is the same then: push (XEP-0357) is only required "on platforms that disallow long-lasting background connections" (footnote 63), and desktops don't
  - Web: none. Core and Advanced need the same two things: a WebSocket (RFC 7395) or BOSH (XEP-0206) connection, and finding it with XEP-0156
- 0004 not done:
  - a room setting's <desc/> and <required/> aren't shown
  - forms sent in messages (e.g. by bots) aren't shown
- 0045 not done:
  - registering with a room (§7.10)
  - requesting voice (§7.13)
  - declining a mediated invitation (§7.8.2)
  - destroying a room (§10.9)
  - editing member/admin/owner/ban lists (§9, §10)
  - a destroyed room still bookmarked is recreated empty on the next join
- 0048 not done:
  - the PEP storage:bookmarks node (XEP-0223), what the current version stores in, isn't read
  - on a server without urn:xmpp:bookmarks:1#compat, rooms bookmarked in kage aren't written to private XML storage, so clients using only that don't see them
- 0077 not done:
  - a server asking more than a username and a password (email, CAPTCHA) can't be registered with; its instructions and URL are only shown in the error
  - changing the password (§3.3) and cancelling the account (§3.2)
  - errors with only an old-style code attribute show no reason
- 0084 not done:
  - an avatar only hosted over HTTP (an <info/> with a url) isn't fetched
- 0147 not done:
  - links opened from other apps aren't handled (see Features)
  - actions other than join (message with a body, subscribe, ...) aren't acted on: the address is used, the rest ignored
- 0153 not done:
  - our presence doesn't carry our photo's hash (vcard-temp:x:update)
  - room participants' vCard photos, and rooms' own (XEP-0486), aren't fetched
- 0191 not done:
  - a message refused because we blocked its recipient shows "not acceptable", not that they're blocked (mellium's stanza.Error drops the <blocked/> condition)
  - a blocked domain, or a full JID, isn't shown on the chats it covers
- 0198 not done:
  - stanzas the server hadn't acknowledged when a stream broke and couldn't be resumed aren't resent (§4)
- 0234 not done:
  - requesting a file (§6.2), several files in one session, ranged transfers
- 0202 not done:
  - others' requests for our time aren't answered
- 0453 not done:
  - no screenshot (schema:screenshot): the site publishes none yet
- 0393 not done:
  - a GPG message decrypted later (UpdateMessageBodyByRowID) loses <unstyled/>
  - desktop notification previews strip styling from an unstyled message
  - directives are hidden, though the spec recommends showing them (§6.2)
  - a reply from a client that sends proper fallback markup still loses a leading quote of its own text
- 0402 not done:
  - a room's name from disco replaces a name another client gave its bookmark
  - on a server without publish-options, rooms aren't bookmarked at all: private XML storage isn't written instead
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
- group chats, admin: member list (add/remove members, admins, owners - muc#admin affiliations)
- group chats, admin: moderation - retract others' messages (XEP-0425)
- group chats: per-room notification setting (all / mentions / none)
- group chats: room avatars (vcard-temp avatar of the room)
- group chats: browse a server's public rooms (disco#items on its conference service) and search search.jabber.network
- group chats: open xmpp: links clicked elsewhere (x-scheme-handler/xmpp desktop entry, `kage open <uri>` handing it to the TUI)
- select & yank text in draft with mouse
- chat view: vim motions for textinput (visual/insert mode emulation)
- preview files text contents (in separate viewport?)
