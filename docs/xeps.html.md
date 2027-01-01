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
| [XEP-0004](https://xmpp.org/extensions/xep-0004.html) Data Forms | partial (2.13.2) | Only inside other protocols: forms sent in messages aren't shown. |
| [XEP-0030](https://xmpp.org/extensions/xep-0030.html) Service Discovery | complete (2.5.0) |  |
| [XEP-0045](https://xmpp.org/extensions/xep-0045.html) Multi-User Chat | complete (1.35.6) |  |
| [XEP-0047](https://xmpp.org/extensions/xep-0047.html) In-Band Bytestreams | complete (2.0.1) | IQs only, for Jingle file transfer. |
| [XEP-0048](https://xmpp.org/extensions/xep-0048.html) Bookmarks | complete (1.2) | Legacy bookmarks, in private XML storage or the PEP storage:bookmarks node, are moved to XEP-0402 and removed from both when the room is left; where the server doesn't keep private XML storage the same (no urn:xmpp:bookmarks:1#compat), rooms bookmarked in kage are written there too. |
| [XEP-0049](https://xmpp.org/extensions/xep-0049.html) Private XML Storage | complete (1.2) | Legacy bookmarks only. |
| [XEP-0054](https://xmpp.org/extensions/xep-0054.html) vcard-temp | complete (1.3.0) |  |
| [XEP-0059](https://xmpp.org/extensions/xep-0059.html) Result Set Management | complete (1.0) |  |
| [XEP-0060](https://xmpp.org/extensions/xep-0060.html) Publish-Subscribe | partial (1.30.0) | PEP only: no subscriptions to pubsub services. |
| [XEP-0066](https://xmpp.org/extensions/xep-0066.html) Out of Band Data | complete (1.6) | jabber:x:oob only; jabber:iq:oob isn't implemented. |
| [XEP-0077](https://xmpp.org/extensions/xep-0077.html) In-Band Registration | partial (2.4) | Account creation, with the server's form for what it asks besides a username and a password, a CAPTCHA included, or a link to its website; changing the password, with the server's form where it asks for the old one too (§3.3.2); deleting the account. |
| [XEP-0082](https://xmpp.org/extensions/xep-0082.html) XMPP Date and Time Profiles | complete (1.1.1) |  |
| [XEP-0084](https://xmpp.org/extensions/xep-0084.html) User Avatar | complete (1.1.5) | An avatar hosted only over HTTP is fetched, from public addresses only, for whoever media.http_avatars allows: by default your own and your contacts'. Yours is published scaled down to at most 192 pixels a side and 32 KB, or smaller if the server says it takes smaller stanzas (XEP-0478). |
| [XEP-0085](https://xmpp.org/extensions/xep-0085.html) Chat State Notifications | complete (2.1) | Sent only to contacts who may see our presence. |
| [XEP-0115](https://xmpp.org/extensions/xep-0115.html) Entity Capabilities | complete (1.6.0) |  |
| [XEP-0147](https://xmpp.org/extensions/xep-0147.html) XMPP URI Scheme Query Components | partial (1.2) | Links in messages open in kage: join asks to join the room, roster and subscribe ask to add the contact, anything else opens the chat, a message's body as its draft. OMEMO keys in a link, as omemo-sid- parameters or a Trust Message URI's (XEP-0434 §9.1.1), verify the contact's devices once the user agrees; keys to distrust are ignored. Links opened from other apps aren't handled. |
| [XEP-0153](https://xmpp.org/extensions/xep-0153.html) vCard-Based Avatars | partial (1.1.1) | Contacts' photos are read; our presence carries our own photo's hash, which kage doesn't set in the vCard itself. Room participants' photos aren't fetched. |
| [XEP-0158](https://xmpp.org/extensions/xep-0158.html) CAPTCHA Forms | partial (1.0.1) | When registering an account only: challenges about a picture (ocr, picture_q, picture_recog), one at a time, and questions in text (qa). Not those about sound or video, nor SHA-256. Challenges to messages and to joining rooms are ignored. |
| [XEP-0163](https://xmpp.org/extensions/xep-0163.html) Personal Eventing Protocol | complete (1.2.2) |  |
| [XEP-0166](https://xmpp.org/extensions/xep-0166.html) Jingle | partial (1.1.2) | content-modify is declined; redirects aren't followed. |
| [XEP-0167](https://xmpp.org/extensions/xep-0167.html) Jingle RTP Sessions | complete (1.2.3) | DTLS-SRTP only, no SDES. |
| [XEP-0176](https://xmpp.org/extensions/xep-0176.html) Jingle ICE-UDP Transport Method | complete (1.1.1) |  |
| [XEP-0184](https://xmpp.org/extensions/xep-0184.html) Message Delivery Receipts | complete (1.4.0) | Answered only to contacts who may see our presence. |
| [XEP-0186](https://xmpp.org/extensions/xep-0186.html) Invisible Command | complete (0.14.0) | Group chats joined while invisible still see us. |
| [XEP-0191](https://xmpp.org/extensions/xep-0191.html) Blocking Command | complete (1.3) | kage blocks contacts' bare addresses. A server blocked by another client shows as blocked on every contact there; one device of a contact blocked by another client isn't shown, since chats are per contact. |
| [XEP-0198](https://xmpp.org/extensions/xep-0198.html) Stream Management | complete (1.6.3) | A message shows as reaching the server when the server acknowledges handling it. A slow acknowledgement is waited for, not taken as a dead connection. Quitting asks the server to acknowledge what was sent and waits up to 2 seconds; messages still unacknowledged are shown as failed, to retry. When a stream can't be resumed, messages the server hadn't acknowledged are resent on the new one; those to a room, not rejoined yet, are shown as failed. Edits, reactions and retractions still unacknowledged are sent again too, in a room once it's rejoined, and after quitting at the next start. |
| [XEP-0199](https://xmpp.org/extensions/xep-0199.html) XMPP Ping | complete (2.0.1) | Pings the server every minute to keep the connection up, and waits for the answer while the connection still shows progress: it's given up on only after 20 seconds with nothing read from the server and nothing sent acknowledged by it (outside Linux, nothing read). Then a dead connection is closed, and a stream whose server acknowledges what's sent but answers nothing is ended with a connection-timeout stream error (RFC 6120 §4.6.1, §4.6.2). On a server without Stream Management (XEP-0198), a ping's answer is what shows sent messages as reaching the server. |
| [XEP-0202](https://xmpp.org/extensions/xep-0202.html) Entity Time | partial (2.0) | Our own time isn't given out, as it would reveal our time zone. |
| [XEP-0203](https://xmpp.org/extensions/xep-0203.html) Delayed Delivery | complete (2.0) |  |
| [XEP-0215](https://xmpp.org/extensions/xep-0215.html) External Service Discovery | complete (1.0.0) |  |
| [XEP-0221](https://xmpp.org/extensions/xep-0221.html) Data Forms Media Element | partial (1.0) | Pictures in registration forms only. |
| [XEP-0223](https://xmpp.org/extensions/xep-0223.html) Persistent Storage of Private Data via PubSub | complete (1.1.1) |  |
| [XEP-0231](https://xmpp.org/extensions/xep-0231.html) Bits of Binary | partial (1.1) | Reading pictures sent along with a registration form only; data that isn't included isn't asked for. |
| [XEP-0234](https://xmpp.org/extensions/xep-0234.html) Jingle File Transfer | partial (0.19.1) | Files go over a WebRTC data channel (XEP-0343) where the two devices can connect, else in-band (XEP-0261), encrypted by default (XEP-0391); sending one unencrypted needs the user's consent. Not done: requesting a file, several files in one session, ranged transfers. |
| [XEP-0245](https://xmpp.org/extensions/xep-0245.html) The /me Command | complete (1.0) |  |
| [XEP-0249](https://xmpp.org/extensions/xep-0249.html) Direct MUC Invitations | complete (1.2) |  |
| [XEP-0261](https://xmpp.org/extensions/xep-0261.html) Jingle In-Band Bytestreams Transport Method | complete (1.0) |  |
| [XEP-0280](https://xmpp.org/extensions/xep-0280.html) Message Carbons | complete (1.0.1) |  |
| [XEP-0293](https://xmpp.org/extensions/xep-0293.html) Jingle RTP Feedback Negotiation | complete (1.0.2) |  |
| [XEP-0294](https://xmpp.org/extensions/xep-0294.html) Jingle RTP Header Extensions Negotiation | complete (1.1.2) |  |
| [XEP-0297](https://xmpp.org/extensions/xep-0297.html) Stanza Forwarding | partial (1.0) | Only inside carbons and MAM results. |
| [XEP-0300](https://xmpp.org/extensions/xep-0300.html) Use of Cryptographic Hash Functions in XMPP | complete (1.0.0) |  |
| [XEP-0308](https://xmpp.org/extensions/xep-0308.html) Last Message Correction | complete (1.2.1) |  |
| [XEP-0313](https://xmpp.org/extensions/xep-0313.html) Message Archive Management | complete (1.1.3) |  |
| [XEP-0320](https://xmpp.org/extensions/xep-0320.html) Use of DTLS-SRTP in Jingle Sessions | complete (1.0.0) |  |
| [XEP-0334](https://xmpp.org/extensions/xep-0334.html) Message Processing Hints | complete (1.0.0) |  |
| [XEP-0338](https://xmpp.org/extensions/xep-0338.html) Jingle Grouping Framework | complete (1.1.1) |  |
| [XEP-0339](https://xmpp.org/extensions/xep-0339.html) Source-Specific Media Attributes in Jingle | complete (1.0.1) | Only the primary SSRC and its RTX (FID group). |
| [XEP-0343](https://xmpp.org/extensions/xep-0343.html) Signaling WebRTC datachannels in Jingle | partial (0.3.1) | For file transfer (XEP-0234). The spec defines no disco feature, so kage advertises urn:xmpp:jingle:transports:dtls-sctp:1. A channel that doesn't open within 30 seconds is replaced by in-band bytestreams (transport-replace). Not done: <channel/> negotiation, several channels in one session. |
| [XEP-0352](https://xmpp.org/extensions/xep-0352.html) Client State Indication | complete (1.0.0) |  |
| [XEP-0353](https://xmpp.org/extensions/xep-0353.html) Jingle Message Initiation | complete (0.8.0) |  |
| [XEP-0357](https://xmpp.org/extensions/xep-0357.html) Push Notifications | wontfix | kage's background service stays connected, so it needs no push service to wake it. |
| [XEP-0359](https://xmpp.org/extensions/xep-0359.html) Unique and Stable Stanza IDs | complete (0.7.0) |  |
| [XEP-0363](https://xmpp.org/extensions/xep-0363.html) HTTP File Upload | complete (1.2.0) | The upload service is looked for on connecting, asking all of the server's services at once, and remembered across reconnects. |
| [XEP-0368](https://xmpp.org/extensions/xep-0368.html) SRV records for XMPP over TLS | complete (1.1.0) | Direct TLS records are tried before StartTLS ones, with the xmpp-client ALPN protocol and certificates checked as for StartTLS; ports 5222 and 5223 only when the domain has no SRV records. |
| [XEP-0373](https://xmpp.org/extensions/xep-0373.html) OpenPGP for XMPP | partial (0.7.0) | Uses the system gpg. The secret key is never backed up to the server (§5). |
| [XEP-0374](https://xmpp.org/extensions/xep-0374.html) OpenPGP for XMPP Instant Messaging | complete (0.2.0) | <signcrypt/> only. Not every key a contact announces is encrypted to (§2.3.1): revoked and expired ones are left out, and so are those the user blocked or, by the trust setting, hasn't confirmed; a key set in gpg_peers is the only one used. |
| [XEP-0380](https://xmpp.org/extensions/xep-0380.html) Explicit Message Encryption | complete (0.4.0) |  |
| [XEP-0384](https://xmpp.org/extensions/xep-0384.html) OMEMO Encryption | complete (0.9.1) | OMEMO 2 and legacy OMEMO (eu.siacs.conversations.axolotl); group chats use legacy OMEMO, which every client in them speaks. |
| [XEP-0391](https://xmpp.org/extensions/xep-0391.html) Jingle Encrypted Transports | complete (0.1.2) | With legacy OMEMO key transport (XEP-0396), as OMEMO 2's carries no key, and AES-128-GCM. An offer whose key can't be decrypted is refused, never taken unencrypted. |
| [XEP-0393](https://xmpp.org/extensions/xep-0393.html) Message Styling | complete (1.1.1) | Span directives are shown, styled as the text they mark (§8); a quotation's '>' is drawn as a bar, and a preformatted block's fence lines aren't shown. |
| [XEP-0396](https://xmpp.org/extensions/xep-0396.html) Jingle Encrypted Transports - OMEMO | complete (0.2.0) | Legacy OMEMO only: OMEMO 2's key transports carry no key. |
| [XEP-0398](https://xmpp.org/extensions/xep-0398.html) User Avatar to vCard-Based Avatars Conversion | complete (1.0.0) | Our avatar is published over PEP only; vCard photos are only read. |
| [XEP-0402](https://xmpp.org/extensions/xep-0402.html) PEP Native Bookmarks | complete (1.2.0) | Bookmarks without autojoin aren't shown. One of a contact, or of anyone with known encryption keys, isn't joined: a server could pass them off as a room to be written to unencrypted. |
| [XEP-0410](https://xmpp.org/extensions/xep-0410.html) MUC Self-Ping | complete (1.1.0) |  |
| [XEP-0420](https://xmpp.org/extensions/xep-0420.html) Stanza Content Encryption | partial (0.5.0) | OMEMO 2's profile only. |
| [XEP-0421](https://xmpp.org/extensions/xep-0421.html) Occupant identifiers for semi-anonymous MUCs | complete (1.0.1) |  |
| [XEP-0424](https://xmpp.org/extensions/xep-0424.html) Message Retraction | complete (0.6.0) | A retraction received hides the message; its content is never deleted. |
| [XEP-0425](https://xmpp.org/extensions/xep-0425.html) Moderated Message Retraction | complete (0.3.2) | A moderator's retraction hides the message, taken only from the room and by the stanza ID it gave; its content is never deleted. Moderators can remove others' messages, from the message's menu. |
| [XEP-0426](https://xmpp.org/extensions/xep-0426.html) Character counting in message bodies | complete (0.3.0) |  |
| [XEP-0428](https://xmpp.org/extensions/xep-0428.html) Fallback Indication | complete (0.2.1) |  |
| [XEP-0444](https://xmpp.org/extensions/xep-0444.html) Message Reactions | complete (0.2.1) |  |
| [XEP-0453](https://xmpp.org/extensions/xep-0453.html) DOAP usage in XMPP | complete (0.1.3) |  |
| [XEP-0454](https://xmpp.org/extensions/xep-0454.html) OMEMO Media sharing | complete (0.1.0) |  |
| [XEP-0461](https://xmpp.org/extensions/xep-0461.html) Message Replies | complete (0.2.1) |  |
| [XEP-0478](https://xmpp.org/extensions/xep-0478.html) Stream Limits Advertisement | complete (0.2.0) | A message larger than the server takes isn't sent, and your avatar is scaled down to fit; keepalives come at least twice within the idle time the server allows. |
