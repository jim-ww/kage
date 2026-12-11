## Bugs
- non-admin participants cannot leave?
- group invite auto-accepts invitation?
- on nixos rebuild, call hangs or something. or one of clients dies

## Calls (XEP compliance)
- don't ring or send <ringing/> for callers without presence subscription (XEP-0353 security)
- carbon of own <proceed/> from another device = answered elsewhere (XEP-0353 dropped <accept/>)
- jingle IQs: answer unknown sid with item-not-found+unknown-session, unknown session-info with unsupported-info; read replies to our IQs, end the call on an error to session-initiate/accept
- send and read XEP-0353 <finish/> after a call ends
- ignore delayed (offline-stored) proposes older than the ring timeout, log them as missed
- XEP-0353 tie-breaking when both sides propose at once
- decode every XEP-0166 reason (busy, gone, general-error, failed-transport, security-error, ...)
- content creator: "responder" for contents the callee adds (XEP-0166)
- XEP-0338 BUNDLE <group/>: send it, read it
- accept plain jingle session-initiate without a XEP-0353 propose; call peers without JMI support with plain jingle
- peer's <unmute/> and audio <mute/>: show them

## Optimization
- optimization speed up cursor message selection in chat and for scrolling
- lags on big window scale

## Refactor
- live tests share the alice/bob devtest accounts, so `go test -tags integration ./...` is flaky two ways: packages run in parallel and fight over the same roster/archive, and MAM paging tests depend on an archive that grows every run. give each test its own throwaway accounts (see newThrowawayAccount) or reset devtest/prosody/data per run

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
