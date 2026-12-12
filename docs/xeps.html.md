# XEP support

The XMPP specifications kage implements, and how far.

XMPP is defined by RFCs and extended by XMPP Extension Protocols ([XEPs](https://xmpp.org/extensions/)). This list is kage's [`kage.doap`](https://github.com/jim-ww/kage/blob/main/kage.doap), the description of the project in the format xmpp.org reads (XEP-0453).

*Complete* means kage does everything the spec asks of a client, *partial* that it does some of it, as the note says. *Planned* ones aren't implemented yet; *wontfix* ones won't be, for the reason given. A version is the version of the spec kage was checked against, requirement by requirement; a spec without one hasn't been checked that closely yet.

| Spec | Status | Notes |
| --- | --- | --- |
| [RFC 6120](https://xmpp.org/rfcs/rfc6120.html) XMPP Core | implemented |  |
| [RFC 6121](https://xmpp.org/rfcs/rfc6121.html) XMPP Instant Messaging and Presence | implemented |  |
| [RFC 7590](https://xmpp.org/rfcs/rfc7590.html) Use of TLS in XMPP | implemented |  |
| [RFC 7622](https://xmpp.org/rfcs/rfc7622.html) XMPP Address Format | implemented |  |
| [XEP-0004](https://xmpp.org/extensions/xep-0004.html) Data Forms | partial (2.13.2) | Only inside other protocols: room configuration, archive queries, publish-options and service discovery. A room's settings kage knows are offered in its form's order; forms in messages and other fields aren't shown. |
| [XEP-0030](https://xmpp.org/extensions/xep-0030.html) Service Discovery | complete (2.5.0) | Answers disco#info and disco#items about itself; asks contacts through their entity caps. |
| [XEP-0045](https://xmpp.org/extensions/xep-0045.html) Multi-User Chat | partial (1.35.6) | Joining (as the nick the room reserved, if any), occupants, nick changes, subjects, private messages, invitations, creating rooms, room settings, kicking, banning and voice. A room that drops us for a technical problem is rejoined; a kick, ban or destroyed room says why. Not done: registering with a room, requesting voice, declining a mediated invitation, destroying a room, editing affiliation lists. |
| [XEP-0048](https://xmpp.org/extensions/xep-0048.html) Bookmarks | partial (1.2) | Read from private XML storage only: rooms set to autojoin there are added to the XEP-0402 bookmarks, and dropped from there when unbookmarked. Nothing else is written there. |
| [XEP-0049](https://xmpp.org/extensions/xep-0049.html) Private XML Storage | complete (1.2) | Only for legacy bookmarks; what other clients stored beside them is kept. |
| [XEP-0054](https://xmpp.org/extensions/xep-0054.html) vcard-temp | planned |  |
| [XEP-0059](https://xmpp.org/extensions/xep-0059.html) Result Set Management | complete (1.0) | Paging MAM results. |
| [XEP-0060](https://xmpp.org/extensions/xep-0060.html) Publish-Subscribe | partial (1.30.0) | Through PEP only: publish, publish-options, node configuration, item retraction, node deletion, and notifications of items published, retracted, purged or deleted. No subscriptions to pubsub services. |
| [XEP-0066](https://xmpp.org/extensions/xep-0066.html) Out of Band Data | complete (1.6) | jabber:x:oob only, on unencrypted file messages, sent and read; only an http(s) or aesgcm URL is taken as a file. jabber:iq:oob is not implemented. |
| [XEP-0077](https://xmpp.org/extensions/xep-0077.html) In-Band Registration | partial (2.4) | Creating an account only, where the server asks for no more than a username and a password, in its data form or its fields. |
| [XEP-0082](https://xmpp.org/extensions/xep-0082.html) XMPP Date and Time Profiles | complete (1.1.1) |  |
| [XEP-0084](https://xmpp.org/extensions/xep-0084.html) User Avatar | complete (1.1.5) | Contacts' avatars fetched when not cached already; our own published (as PNG, open to anyone) and removed. Avatars hosted over HTTP aren't fetched. |
| [XEP-0085](https://xmpp.org/extensions/xep-0085.html) Chat State Notifications | complete (2.1) | Discovered implicitly (§5.1), and only with who may see our presence. composing while typing, paused over a draft left alone, inactive then gone for a chat no window shows for 2 and 10 minutes (never gone in a room), never the same state twice running. Threads aren't used. |
| [XEP-0115](https://xmpp.org/extensions/xep-0115.html) Entity Capabilities | complete (1.6.0) | Our caps on every available presence; contacts' verified and cached across restarts. |
| [XEP-0147](https://xmpp.org/extensions/xep-0147.html) XMPP URI Scheme Query Components | partial (1.2) | Links can be pasted where an address is asked for: a join link's password is used when joining. A room's info shows its join link. Links opened from other apps aren't handled. |
| [XEP-0153](https://xmpp.org/extensions/xep-0153.html) vCard-Based Avatars | planned |  |
| [XEP-0163](https://xmpp.org/extensions/xep-0163.html) Personal Eventing Protocol | complete (1.2.2) | Subscribes with +notify in entity capabilities; nothing is published unless the account has the pubsub/pep identity, and notifications are acted on only from a bare JID, never inside a carbon. |
| [XEP-0166](https://xmpp.org/extensions/xep-0166.html) Jingle | partial (1.1.2) | RTP sessions over ICE-UDP only; content-modify is declined with feature-not-implemented; redirects aren't followed. |
| [XEP-0167](https://xmpp.org/extensions/xep-0167.html) Jingle RTP Sessions | complete (1.2.3) | Audio and video; every session-info message; DTMF as RFC 4733 telephone events. SRTP keyed by DTLS (XEP-0320) only, not SDES. |
| [XEP-0176](https://xmpp.org/extensions/xep-0176.html) Jingle ICE-UDP Transport Method | complete (1.1.1) | Trickle ICE; restarts by transport-replace (sent and taken) and by transport-info (taken). No raw UDP fallback. |
| [XEP-0184](https://xmpp.org/extensions/xep-0184.html) Message Delivery Receipts | complete (1.4.0) | Requested on content messages, never in a room, and of a device only if it says it supports them; answered only to our own account and contacts who see our presence, never for a carbon, archived or room message. |
| [XEP-0186](https://xmpp.org/extensions/xep-0186.html) Invisible Command | complete (0.14.0) | Offered only where the server has it. Contacts' presence is still seen. Group chats joined while invisible see us there. |
| [XEP-0191](https://xmpp.org/extensions/xep-0191.html) Blocking Command | complete (1.3) | A contact is blocked or unblocked from their chat; changes made on other devices are shown. Only whole addresses are blocked. |
| [XEP-0198](https://xmpp.org/extensions/xep-0198.html) Stream Management | planned |  |
| [XEP-0199](https://xmpp.org/extensions/xep-0199.html) XMPP Ping | complete (2.0.1) | Pings our server; answers our server and contacts who see our presence. |
| [XEP-0202](https://xmpp.org/extensions/xep-0202.html) Entity Time | partial (2.0) | Asks our server for its time on connecting, so messages kage dates sort with the ones the server stamps. Doesn't answer others asking for ours, which would give away our time zone. |
| [XEP-0203](https://xmpp.org/extensions/xep-0203.html) Delayed Delivery | complete (2.0) | Read on messages, carbons and archive results; the earliest stamp dates a message. |
| [XEP-0215](https://xmpp.org/extensions/xep-0215.html) External Service Discovery | complete (1.0.0) | STUN and TURN services and their credentials, asked for per call; pushes are acknowledged. |
| [XEP-0223](https://xmpp.org/extensions/xep-0223.html) Persistent Storage of Private Data via PubSub | complete (1.1.1) | For bookmarks, the only private data kage keeps on the server: stored only where it honours publish-options, on a node kept and visible only to us. |
| [XEP-0234](https://xmpp.org/extensions/xep-0234.html) Jingle File Transfer | planned |  |
| [XEP-0245](https://xmpp.org/extensions/xep-0245.html) The /me Command | complete (1.0) | A message starting with "/me " is shown as an asterisk, the sender's name and the rest, in italics. |
| [XEP-0249](https://xmpp.org/extensions/xep-0249.html) Direct MUC Invitations | complete (1.2) | Sent and received. Anyone whose devices don't take them is invited through the room instead. One invitation per room is shown, none for a room we're in or one we sent from another device. A room continuing a one-to-one chat isn't marked as such. |
| [XEP-0261](https://xmpp.org/extensions/xep-0261.html) Jingle In-Band Bytestreams Transport Method | planned |  |
| [XEP-0280](https://xmpp.org/extensions/xep-0280.html) Message Carbons | complete (1.0.1) | Enabled on every stream; carbons taken only from our own account, never answered with receipts. |
| [XEP-0293](https://xmpp.org/extensions/xep-0293.html) Jingle RTP Feedback Negotiation | complete (1.0.2) |  |
| [XEP-0294](https://xmpp.org/extensions/xep-0294.html) Jingle RTP Header Extensions Negotiation | complete (1.1.2) |  |
| [XEP-0297](https://xmpp.org/extensions/xep-0297.html) Stanza Forwarding | partial (1.0) | Read inside carbons and MAM results; a message forwarded on its own is shown by its body only. |
| [XEP-0308](https://xmpp.org/extensions/xep-0308.html) Last Message Correction | complete (1.2.1) | Any of our own text messages can be corrected, always against the original's id, a reply re-sent with its reply. Corrections apply only from the original's sender: the same bare JID, or in rooms and their private chats the same occupant-id, else the same nick not seen leaving since. |
| [XEP-0313](https://xmpp.org/extensions/xep-0313.html) Message Archive Management | complete (1.1.3) | Our own archive per contact, without rooms' messages, and each room's own; results checked against the query and archive asked. |
| [XEP-0320](https://xmpp.org/extensions/xep-0320.html) Use of DTLS-SRTP in Jingle Sessions | complete (1.0.0) |  |
| [XEP-0334](https://xmpp.org/extensions/xep-0334.html) Message Processing Hints | complete (1.0.0) | store on reactions, retractions and call messages. |
| [XEP-0338](https://xmpp.org/extensions/xep-0338.html) Jingle Grouping Framework | complete (1.1.1) | BUNDLE; other semantics are carried to SDP as they are. |
| [XEP-0339](https://xmpp.org/extensions/xep-0339.html) Source-Specific Media Attributes in Jingle | complete (1.0.1) | The primary SSRC and its RTX SSRC (FID group); other sources are dropped, as pion takes one stream per content. |
| [XEP-0352](https://xmpp.org/extensions/xep-0352.html) Client State Indication | planned |  |
| [XEP-0353](https://xmpp.org/extensions/xep-0353.html) Jingle Message Initiation | complete (0.8.0) |  |
| [XEP-0357](https://xmpp.org/extensions/xep-0357.html) Push Notifications | wontfix | kage's background service stays connected, so it needs no push service to wake it. |
| [XEP-0359](https://xmpp.org/extensions/xep-0359.html) Unique and Stable Stanza IDs | complete (0.7.0) | origin-id on every message we send; a room's stanza-id trusted only from a room that says it assigns them. |
| [XEP-0363](https://xmpp.org/extensions/xep-0363.html) HTTP File Upload | complete (1.2.0) | The account's server is searched for an upload service; a slot is used only over HTTPS, with the headers it allows, newlines stripped. A file over the service's max-file-size isn't sent. |
| [XEP-0368](https://xmpp.org/extensions/xep-0368.html) SRV records for XMPP over TLS | complete (1.1.0) | A server's xmpps-client records are tried before its xmpp-client ones, with SNI and ALPN set. |
| [XEP-0373](https://xmpp.org/extensions/xep-0373.html) OpenPGP for XMPP | partial (0.7.0) | Keys announced, followed and announced again over PEP; messages signed and encrypted with the system gpg to every key the contact announces that the trust policy lets have them, and to our own; received ones verified against the sender's announced keys and xmpp: User ID. The secret key is never backed up to the server (§5). |
| [XEP-0374](https://xmpp.org/extensions/xep-0374.html) OpenPGP for XMPP Instant Messaging | complete (0.2.0) | GPG chats: <signcrypt/> only, with a fallback body, a store hint and EME; the body, reply and correction in the payload are read. |
| [XEP-0380](https://xmpp.org/extensions/xep-0380.html) Explicit Message Encryption | complete (0.4.0) | Every OMEMO and OpenPGP message says so; a message encrypted with anything kage can't decrypt is shown as such, not by its fallback body. |
| [XEP-0384](https://xmpp.org/extensions/xep-0384.html) OMEMO Encryption | complete (0.9.1) | urn:xmpp:omemo:2 and the legacy eu.siacs.conversations.axolotl in chats; private rooms are encrypted with the legacy one, which every client in them speaks. |
| [XEP-0393](https://xmpp.org/extensions/xep-0393.html) Message Styling | complete (1.1.1) | Received messages are styled: block quotes set apart by a bar, preformatted blocks highlighted, spans shown without their directives. A message whose sender sends <unstyled/> is shown as written. |
| [XEP-0398](https://xmpp.org/extensions/xep-0398.html) User Avatar to vCard-Based Avatars Conversion | planned |  |
| [XEP-0402](https://xmpp.org/extensions/xep-0402.html) PEP Native Bookmarks | complete (1.2.0) | Rooms set to autojoin are joined on connecting and when another client bookmarks them, and left when it unbookmarks them or turns autojoin off. Other clients' extensions are kept. Bookmarks without autojoin aren't shown. |
| [XEP-0410](https://xmpp.org/extensions/xep-0410.html) MUC Self-Ping | complete (1.1.0) | A room silent for 5 minutes is pinged, and rejoined if it no longer has us. One that doesn't answer is asked again later; that isn't shown. |
| [XEP-0420](https://xmpp.org/extensions/xep-0420.html) Stanza Content Encryption | partial (0.5.0) | OMEMO 2's profile: the body, and the reply or correction it is, in an envelope with rpad, from and to, which are checked, as is a time; those beside it are ignored. |
| [XEP-0421](https://xmpp.org/extensions/xep-0421.html) Occupant identifiers for semi-anonymous MUCs | complete (1.0.1) | Trusted only in rooms that say they assign them: recognises our own messages after a nick change, and who may correct or retract a message or owns a reaction. |
| [XEP-0424](https://xmpp.org/extensions/xep-0424.html) Message Retraction | complete (0.6.0) | A received retraction only flags the message; content is never deleted. Taken only from the original's sender (in a semi-anonymous room by occupant-id), a correction's id retracting the original; room messages retracted by their stanza-id, within the room's max-age. A contact's client isn't asked for a limit; reasons aren't shown. |
| [XEP-0426](https://xmpp.org/extensions/xep-0426.html) Character counting in message bodies | complete (0.3.0) | Fallback ranges sent and received count code points, with no normalization; one inside a grapheme cluster splits it. |
| [XEP-0428](https://xmpp.org/extensions/xep-0428.html) Fallback Indication | complete (0.2.1) | Marks reply quotes and retraction bodies; every reply fallback range received is hidden, counted in code points. |
| [XEP-0444](https://xmpp.org/extensions/xep-0444.html) Message Reactions | complete (0.2.1) | Sent with a store hint, in a room by its stanza-id; one naming a correction applies to the original, one older than its sender's last is ignored, and ours an error answers is reverted. In a room a reactor is known by occupant-id or real JID, else by nick across its holders as far as seen. Only the reactions a room says it takes are offered and sent; a contact isn't asked for theirs. |
| [XEP-0453](https://xmpp.org/extensions/xep-0453.html) DOAP usage in XMPP | complete (0.1.3) | This file. |
| [XEP-0454](https://xmpp.org/extensions/xep-0454.html) OMEMO Media sharing | complete (0.1.0) | Files sent in encrypted chats, opened and saved decrypted, never as links; a thumbnail sent with one is left out. |
| [XEP-0461](https://xmpp.org/extensions/xep-0461.html) Message Replies | complete (0.2.1) | A reply names its target's author and quotes it as a marked fallback, which is hidden on receipt. In a room it refers by the room's stanza-id; a message the room gave none is quoted only. |
