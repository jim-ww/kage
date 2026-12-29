https://xmpp.org/software/software-comparison/?app=Conversations&app=kage&app=Dino
## TODO
- option to slide down left panel up to length of avatars (as minimum)
- bug: hover on chat list item thinks user is hovering, even if cursor isnt on winow screen at all
- add global 'no emoji' config option, if not exists
- bug: a TUI crash loses the text typed since the last draft autosave (3 seconds after typing pauses): FlushDraft (main.go) only runs on a normal exit. Save it on a panic too

### Left from the review of 2026-12-27
Found by reading the code or by a test, on 82418077: line numbers aside, reproduce each in a test before fixing.
- security:
  - messages signed by an OpenPGP key still waiting for the user's trust look like any other; OMEMO ones are marked (Message.UntrustedKey), readOpenPGP doesn't say
  - config.toml in the current directory is read (config.candidatePaths), and its password_cmd runs
  - the database and the socket rely on their parent directory's permissions
  - contacts' announced OpenPGP keys are imported into the user's own GnuPG keyring (syncOpenPGPKeys)
- daemon:
  - a room's history keeps a gap when the room no longer knows the id it's read on from (syncRoomArchive): it takes the latest 50 instead, where a contact's archive is read on by time (recoverMAMCursor)
  - more than 2000 messages missed in a room are read only in part until the next time it's joined (roomArchiveMaxPages)
  - calls with a client that has no XEP-0353 (handlePlainInitiate, replaceCall in callsession.go): both calling at once turn each other down as busy, where XEP-0166 §7.2.16 has the lower session ID stand and the other refused with conflict and tie-break; our session given up for their propose isn't terminated
  - ? new contacts loaded by a connection the user ends just then (want.Err() after connectAccountLive, in account.go and adapter.go) are never told to an attached TUI: the next connection takes them for known
  - an account saved as invisible comes online visible, while shown as invisible, if the server has no XEP-0186 or doesn't answer whether it does (sendInitialPresence in own_status.go)
  - invisibility refused on a new stream leaves it without any presence, so nothing arrives live, and only the log says so (sendInitialPresence): decide what to do instead
  - "online" chosen in kage isn't kept over another status in config.toml: it's saved as none (config.SetAccountStatus), and the next start takes config.toml's
  - ? on shutdown the database may close before the last server ack is stored (background.go, Shutdown)
- UI speed:
  - any small change renders every loaded message again (ui/viewport_refresh.go): felt from about 2000 messages
  - memory grows with sixel previews (ui/sixel.go)
  - avatars are loaded before the window shows: a hostile one delays it by about a second
- UI bugs:
  - an edit confirmed with its text unchanged sends nothing, yet the UI forgets it told the contact "composing" (typingSent in ui/message_actions.go): they go on seeing us type
  - resizing the window scrolls the chat to the bottom
  - after a long edit of the last message the chat stops following new ones
  - the mouse wheel over the account list switches chats
  - the account list doesn't scroll: at 24 rows, accounts after the 11th can't be seen
  - the chat list's preview shows a deleted unsent message, or not the last one
  - clearing the chat filter jumps to another chat; a draft that fails to save says nothing; a removed account's chat stays open for typing
- code and tests:
  - the UI's message handlers repeat the same steps and have drifted apart, hence some of the bugs above
  - syncArchive (account.go) is only called by tests
  - TestTightenAttachmentCache fails when run alone; TestRegisterWithRoomLive always does (the room takes registrations only from its members)
  - no test checks that every event broadcast is one of events (ipc_rpc.go): one that isn't is dropped with only a log line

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
- auto adjust video/audio call quality on bad internet connection, while respecting/trying to go back to user preffered one?
- ? ui: add more clear mic/video
- security: should also encrypt saved attachments?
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
