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
- audit, in order:
  - encryption: 0163, 0060
  - messaging: 0085, 0184, 0308, 0424, 0428, 0426, 0444, 0461, 0066, 0363, 0393
  - group chats: 0045, 0249, 0402, 0048, 0049, 0410, 0421, 0004
  - contacts and account: 0191, 0186, 0077, 0084, 0202, 0147
  - 0453 itself
- 0373/0374 (OpenPGP for XMPP and its IM profile), against 0.7.0/0.2.0:
  - messages are the armored output of gpg --encrypt in the body: must be <signcrypt/> (to, time, rpad, payload), signed, encrypted to the peer's keys and our own, raw bytes in base64 in <openpgp/>, with a fallback body, a store hint and EME (0373 §3.1, 0374 §2.2, §3.2)
  - received ones aren't verified: signature valid, by one of the sender's keys, which has a User ID xmpp:<sender>; a <to/> matching the message's; time plausible (0373 §3.2)
  - only the newest announced key is used: all of them must be (0374 §2.3.1)
  - no +notify for key changes, no reannouncing our key when it's dropped from the list (§4.5, §6.3)
  - no way for the user to assign trust to a peer's key (§9): trust-model always
  - urn:xmpp:openpgp:im:0 not advertised (0374 §2.1)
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
