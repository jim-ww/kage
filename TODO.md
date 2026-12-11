## Bugs
- non-admin participants cannot leave?
- group invite auto-accepts invitation?
- on nixos rebuild, call hangs or something. or one of clients dies

## Optimization
- optimization speed up cursor message selection in chat and for scrolling
- lags on big window scale

## Refactor
- live tests share the alice/bob devtest accounts, so `go test -tags integration ./...` is flaky two ways: packages run in parallel and fight over the same roster/archive, and MAM paging tests depend on an archive that grows every run. give each test its own throwaway accounts (see newThrowawayAccount) or reset devtest/prosody/data per run

## XEP compliance
kage.doap (XEP-0453) is the record. Per XEP: read the current spec, list every MUST/SHOULD, check each against the code, put what's wrong here under the XEP, fix one commit at a time, then set its status, <xmpp:version> (the spec version audited) and note.
- XEP-0384 0.9.1 (OMEMO 2; legacy OMEMO is the other protocol and stays as it is):
  - §5.3.2 bundles are items of one node, urn:xmpp:omemo:2:bundles, item id the device id, max_items max and open access (publish-options, reconfigured if they don't apply); now each has a node of its own, which OMEMO 2 clients don't look for. Old nodes read as a fallback and ours deleted
  - §5.5.1, §5.6 the payload is a XEP-0420 envelope (content with the body, rpad, from; to in a room), and a received one is read as one, its from checked against the sender; now the bare text is encrypted
  - §6 a fresh device id is checked against our device list before it's first published
  - §5.3.1 a push of our own device list without our device re-announces it
  - §5.6 the bundle is republished once a prekey is used, not at the next connect
  - §6 after building a session from a key exchange, an empty message goes back to its device
  - §6 a message from a device not on the sender's list refetches their list
  - §7 decryption errors don't rebuild sessions by themselves (only a missing session does, §6); a session can be replaced by hand, per chat
  - §6 heartbeat when a ratchet's first message has a counter of 53 or more: needs omemo-go to report the counter
  - §5.7 an <opt-out/> is shown
- audit, in order:
  - encryption: 0384, 0454, 0373, 0163, 0060
  - messaging: 0085, 0184, 0308, 0424, 0428, 0426, 0444, 0461, 0066, 0363, 0393
  - group chats: 0045, 0249, 0402, 0048, 0049, 0410, 0421, 0004
  - contacts and account: 0191, 0186, 0077, 0084, 0202, 0147
  - 0453 itself
- check against XEP-0479 (Compliance Suites 2023) client tables for Core, IM, Mobile, A/V Calling; record the level reached and add missing XEPs as planned or wontfix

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
