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
- RFC 6121:
  - §4.5.4 unavailable presence from a contact's bare JID takes every resource of theirs offline
  - §4.5.1 unavailable presence before closing the stream
  - §3.1.1, §3.1.4 subscription presences carry an id
  - §4.3 no presence probes: the server sends contacts' presence after initial presence and on approval
  - §2.2 roster fetched before initial presence
  - §2.6 roster versioning, when the server offers it
  - §3.1.4 a subscription request is put to the user, not approved by itself; approved on its own only from someone we asked for theirs
- audit, in order:
  - stream and session: RFC 6120, RFC 6121
  - archive and ids: 0313, 0059, 0359, 0334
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
