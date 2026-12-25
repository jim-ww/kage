package xmpp

import (
	"encoding/xml"
	"log/slog"
	"strings"
	"time"

	omemolib "github.com/jim-ww/omemo-go"
	"mellium.im/xmlstream"
	"mellium.im/xmpp/bookmarks"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/stanza"
)

// Event is a value received from a Client's event stream.
type Event interface{ isEvent() }

// MessageEvent is an incoming chat message.
type MessageEvent struct {
	ID     string
	From   string
	Body   string // fallback-quote already stripped if this is a XEP-0461 reply
	SentAt time.Time

	// ReplaceID is non-empty if this is a XEP-0308 correction of an earlier
	// message with this ID.
	ReplaceID string

	// ReplyToID is non-empty if this is a XEP-0461 reply to the message with
	// this ID.
	ReplyToID string

	// Unstyled is set when the sender asks for Body not to be styled
	// (XEP-0393 §7); an encrypted message's envelope may ask too.
	Unstyled bool

	// RetractID is set for a XEP-0424 retraction of that message; then only
	// ID, From and SentAt mean anything.
	RetractID string
	// Moderated is set on a retraction by a room's moderator (XEP-0425),
	// which only the room itself sends; RetractID is then the room's
	// stanza ID of the message.
	Moderated bool

	// ReactionTargetID is set for a XEP-0444 update: Reactions is the
	// sender's whole set on that message, maybe empty.
	ReactionTargetID string
	Reactions        []string

	// Encrypted is non-nil if this is a XEP-0384 OMEMO message; Body/other
	// fields carry no meaningful content and the caller must decrypt this
	// (crypto/omemo) to get the actual message.
	Encrypted *OmemoEncryptedElem

	// EncryptedV1 is non-nil if this is a legacy
	// (eu.siacs.conversations.axolotl) OMEMO message; same shape as
	// Encrypted otherwise.
	EncryptedV1 *OmemoEncryptedElemV1

	// OpenPGP is set if this is an OpenPGP for XMPP message: the signed
	// and encrypted <signcrypt/> (XEP-0373 §3.1), to be verified and
	// decrypted by the caller. Body is empty.
	OpenPGP []byte

	// Unreadable is the name of the encryption the message says it's
	// encrypted with (XEP-0380) when kage can't decrypt it; Body is then
	// only its fallback.
	Unreadable string

	// OOBURLs are the URLs marked as files (XEP-0066); plaintext only.
	OOBURLs []string

	// Outgoing is set for a "sent" carbon (XEP-0280), our other device's
	// message: the chat is with To.
	Outgoing bool

	// ChatStates is set if the message carried a chat state (XEP-0085):
	// one without, from a contact, says they don't do chat states.
	ChatStates bool

	// To is the stanza's original recipient. Only meaningful (and only set)
	// when Outgoing is true; a normal inbound message is always addressed
	// to us, so callers key ordinary messages off From instead.
	To string

	// Groupchat is set for a message in a room (XEP-0045): From is the
	// sender's occupant JID, room/nick.
	Groupchat bool

	// MUCPrivate is set for a message sent privately between occupants of a
	// room: From (To, for an Outgoing one) is the other's occupant JID.
	MUCPrivate bool

	// RoomStanzaID is the id a room assigned its message (XEP-0359), to be
	// trusted only from a room that says it assigns them (RoomInfo), which
	// replies and reactions in a room refer to it by.
	RoomStanzaID string

	// OccupantID is the room's id for the sender (XEP-0421), to be trusted
	// only if the room says it stamps them (RoomInfo.OccupantID).
	OccupantID string

	// RealJID is the sender's bare JID where a room's archive says it
	// (ArchivedMessage.RealJID): live, it's known from their presence.
	RealJID string
}

func (MessageEvent) isEvent() {}

// PresenceEvent is an incoming presence update.
type PresenceEvent struct {
	From string
	// Available is false for unavailable/error/subscription-management
	// presence (RFC 6121 §4.7.1) — anything other than a plain "here I am"
	// broadcast.
	Available bool
	// Show is the optional <show/> value when Available is true: "" (plain
	// online), "chat", "away", "xa", or "dnd".
	Show string

	// Caps is the XEP-0115 entity capabilities element carried on this
	// presence, if any - nil if the sender didn't include one.
	Caps *capsElem

	// VCardPhoto is the SHA-1 of the sender's vCard photo, "" for none,
	// when VCardPhotoKnown (XEP-0153 §3.2); the sender didn't say
	// otherwise.
	VCardPhoto      string
	VCardPhotoKnown bool
}

func (PresenceEvent) isEvent() {}

// SubscriptionRequestEvent is From asking for our presence (RFC 6121 §3.1).
type SubscriptionRequestEvent struct {
	From string
}

func (SubscriptionRequestEvent) isEvent() {}

// RosterPushEvent is a roster item changed (RFC 6121 §2.1.6).
type RosterPushEvent struct {
	JID string

	// Name is the roster item's display nickname, empty if it has none.
	Name string

	// Subscription is RFC 6121's subscription state: "none", "to", "from",
	// "both", or "remove" (the item was deleted - Removed reports that more
	// directly).
	Subscription string

	// Ask is true when a subscription request we sent is still pending the
	// contact's approval (the item's ask="subscribe" attribute).
	Ask bool

	// Removed is true when this push deletes the item
	// (subscription="remove"), rather than changing it.
	Removed bool

	// Groups are the roster groups the item belongs to, if any.
	Groups []string

	// Ver is the roster's version after this push (RFC 6121 §2.6), ""
	// if the server keeps none: the one to ask for next time.
	Ver string
}

func (RosterPushEvent) isEvent() {}

// BlocklistPushEvent is a change to our server's blocklist (XEP-0191),
// made by any of our devices.
type BlocklistPushEvent struct {
	// JIDs were blocked, or unblocked; none unblocked means all were.
	JIDs    []string
	Blocked bool
}

func (BlocklistPushEvent) isEvent() {}

// MessageBouncedEvent is our message ID come back undelivered from From
// (RFC 6120 §8.3), with the error as Reason.
type MessageBouncedEvent struct {
	ID     string
	From   string
	Reason string
}

func (MessageBouncedEvent) isEvent() {}

// ChatStateEvent is an incoming XEP-0085 chat state notification, standalone
// or attached to a regular message.
type ChatStateEvent struct {
	From  string
	State ChatState
	// Groupchat is an occupant's state in the room From is in, not in a
	// private chat with them.
	Groupchat bool
}

func (ChatStateEvent) isEvent() {}

// MessagesHandledEvent is the server acknowledging it handled these
// messages of ours (XEP-0198 §4): they reached it.
type MessagesHandledEvent struct {
	Messages []SentMessage
}

func (MessagesHandledEvent) isEvent() {}

// MessageDeliveredEvent is a XEP-0184 delivery receipt: the peer acknowledged
// receipt of the message we sent with this ID.
type MessageDeliveredEvent struct {
	ID   string
	From string
}

func (MessageDeliveredEvent) isEvent() {}

// DeviceListChangedEvent is a PEP push (XEP-0163): From's OMEMO device list
// changed, to re-fetch.
type DeviceListChangedEvent struct {
	From     string
	Protocol omemolib.Protocol
}

func (DeviceListChangedEvent) isEvent() {}

// AvatarChangedEvent is a PEP push: From's avatar changed, to re-fetch (see
// FetchAvatarMetadata).
type AvatarChangedEvent struct {
	From string
}

func (AvatarChangedEvent) isEvent() {}

// OpenPGPKeysChangedEvent is a PEP push: the keys From announces changed,
// to fetch again (XEP-0373 §4.5); the push may not carry them.
type OpenPGPKeysChangedEvent struct {
	From string
}

func (OpenPGPKeysChangedEvent) isEvent() {}

// Events returns the channel of incoming events, populated for the lifetime
// of the connection (from Dial until Close). The channel closes once the
// session ends.
func (c *Client) Events() <-chan Event {
	return c.events
}

// fromOwnAccount reports whether a stanza from from was sent by our own
// account (our bare JID), as a carbon or an archive result must be. No from
// at all is the server speaking for our account (RFC 6120 §8.1.2.1).
func (c *Client) fromOwnAccount(from jid.JID) bool {
	return from.Equal(jid.JID{}) || from.Equal(c.JID.Bare())
}

// pubsubFrom is who a PEP push is about: from, or with no from at all our
// own account, its server speaking for it - how our own nodes' pushes
// arrive (RFC 6120 §8.1.2.1).
func (c *Client) pubsubFrom(from jid.JID) string {
	if from.Equal(jid.JID{}) {
		return c.JID.Bare().String()
	}
	return from.String()
}

func (c *Client) handleStanza(t xmlstream.TokenReadEncoder, start *xml.StartElement) {
	if start.Name.Space == smNS {
		if c.sm != nil {
			c.handleStreamMgmt(t, start)
		}
		return
	}
	switch start.Name.Local {
	case "iq":
		// IQs to us, like disco#info (disco.go), and answers to the
		// Jingle IQs and bytestream blocks we sent without waiting;
		// answers to the rest don't get here.
		if c.jingleReply(t, start) || c.ibbReply(t, start) {
			return
		}
		if err := c.discoMux.HandleXMPP(t, start); err != nil {
			slog.Warn("handling incoming iq", "err", err)
		}
	case "message":
		d := xml.NewTokenDecoder(t)
		var msg messageBody
		// Errors on the closing tag even when it decoded, the stream being
		// inside the element already.
		_ = d.DecodeElement(&msg, start)
		logXML("IN", c.JID.String(), msg)

		// An error is our own message bounced, often with our payload in it,
		// which isn't the recipient's: only its ID and error count.
		if msg.Type == stanza.ErrorMessage {
			c.enqueue(MessageBouncedEvent{ID: msg.ID, From: msg.From.String(), Reason: bounceReason(msg.Error)})
			return
		}

		// Every delay on the way counts, the carbon's own included.
		delays := msg.Delay

		// Carbons (XEP-0280) are unwrapped. A "sent" one is from our own JID,
		// its chat being To. Only our own account forwards them: from anyone
		// else, a carbon is a forgery passing someone's message off as
		// another's, or as one of ours (XEP-0280 §11), and is dropped.
		outgoing := false
		carbon := msg.CarbonReceived != nil || msg.CarbonSent != nil
		if carbon {
			if !c.fromOwnAccount(msg.From) {
				slog.Warn("dropping a carbon not from our own account", "from", msg.From.String())
				return
			}
		}
		switch {
		case msg.CarbonReceived != nil:
			delays = append(delays, msg.CarbonReceived.Forwarded.Delay...)
			msg = msg.CarbonReceived.Forwarded.Message
		case msg.CarbonSent != nil:
			delays = append(delays, msg.CarbonSent.Forwarded.Delay...)
			msg = msg.CarbonSent.Forwarded.Message
			outgoing = true
		}
		if carbon {
			delays = append(delays, msg.Delay...)
		}

		if msg.MAMResult != nil {
			// Only from the archive asked: our account's, like carbons, or
			// the room queried.
			c.dispatchArchiveResult(msg.MAMResult, msg.From)
			return
		}

		if msg.Received != nil {
			c.enqueue(MessageDeliveredEvent{ID: msg.Received.ID, From: msg.From.String()})
			return
		}

		// Not for a carbon: the device it was sent to answers for a received
		// one, and a sent one is ours (XEP-0280 §10.4).
		// Nor in a room, where everyone would answer (XEP-0184 §5.3).
		if msg.Request != nil && msg.ID != "" && !carbon && msg.Type != stanza.GroupChatMessage && c.receiptAllowed(msg.From) {
			// The receipt, written onto t as mellium's receipts.Handler does.
			reply := stanza.Message{To: msg.From, Type: msg.Type}
			_, err := xmlstream.Copy(t, reply.Wrap(xmlstream.Wrap(nil, xml.StartElement{
				Name: xml.Name{Space: receiptsNS, Local: "received"},
				Attr: []xml.Attr{{Name: xml.Name{Local: "id"}, Value: msg.ID}},
			})))
			if err != nil {
				slog.Warn("sending delivery receipt", "id", msg.ID, "err", err)
			}
		}

		// A PEP service sends notifications from the owner's bare JID, and
		// never as a carbon (XEP-0163 §4.3.1); anything else isn't one.
		if msg.PubsubEvent != nil && (carbon || msg.From.Resourcepart() != "") {
			return
		}
		if msg.PubsubEvent != nil {
			switch msg.PubsubEvent.node() {
			case omemoDevicesNode:
				c.enqueue(DeviceListChangedEvent{From: c.pubsubFrom(msg.From), Protocol: omemolib.ProtocolV2})
				return
			case omemoV1DevicesNode:
				c.enqueue(DeviceListChangedEvent{From: c.pubsubFrom(msg.From), Protocol: omemolib.ProtocolV1})
				return
			case avatarMetadataNode:
				c.enqueue(AvatarChangedEvent{From: c.pubsubFrom(msg.From)})
				return
			case pepMetadataNode:
				c.enqueue(OpenPGPKeysChangedEvent{From: c.pubsubFrom(msg.From)})
				return
			case bookmarks.NS:
				// Only ours are of any use to us.
				if c.fromOwnAccount(msg.From) {
					c.enqueue(BookmarksChangedEvent{})
				}
				return
			}
		}

		groupchat := msg.Type == stanza.GroupChatMessage
		if groupchat && msg.Subject != nil && msg.Body == "" && msg.Thread == "" {
			c.enqueue(RoomSubjectEvent{Room: msg.From.Bare().String(), Nick: msg.From.Resourcepart(), Subject: *msg.Subject})
			return
		}
		if msg.MUCUser != nil && msg.From.Resourcepart() == "" && hasStatus(msg.MUCUser.Status, MUCStatusConfig) {
			c.enqueue(RoomConfigChangedEvent{Room: msg.From.Bare().String()})
			return
		}
		if f := msg.Form; f != nil && f.Type == "form" && f.value("FORM_TYPE") == mucRequestNS && msg.From.Resourcepart() == "" {
			if nick := f.value("muc#roomnick"); !outgoing && nick != "" {
				ev := VoiceRequestEvent{Room: msg.From.Bare().String(), Nick: nick}
				if j, err := jid.Parse(f.value("muc#jid")); err == nil {
					ev.JID = j.Bare().String()
				}
				c.enqueue(ev)
			}
			return
		}
		if d := msg.MUCUser; d != nil && d.Decline != nil && msg.From.Resourcepart() == "" {
			if !outgoing {
				ev := RoomInviteDeclinedEvent{Room: msg.From.Bare().String(), Reason: d.Decline.Reason}
				if from, err := jid.Parse(d.Decline.From); err == nil {
					ev.From = from.Bare().String()
				}
				c.enqueue(ev)
			}
			return
		}
		// One we sent from another device invites someone else.
		if inv, ok := c.roomInvite(msg); ok {
			if !outgoing {
				c.enqueue(inv)
			}
			return
		}
		// Stamps what a message in a room carries on every event made of it.
		room := func(ev MessageEvent) MessageEvent {
			ev.Unstyled = msg.Unstyled != nil
			ev.Groupchat = groupchat
			ev.MUCPrivate = !groupchat && msg.MUCUser != nil
			if groupchat {
				ev.RoomStanzaID = msg.stanzaIDBy(msg.From.Bare().String())
			}
			if (groupchat || ev.MUCPrivate) && msg.OccupantID != nil {
				ev.OccupantID = msg.OccupantID.ID
			}
			if groupchat && ev.ID == "" {
				ev.ID = ev.RoomStanzaID
			}
			return ev
		}

		if ev, ok := msg.jmiEvent(); ok {
			ev.Delayed, ev.SentAt = len(delays) > 0, sentAt(c.Now(), delays)
			c.enqueue(ev)
			return
		}

		// A sent carbon's chat state is our own, typed on another of our
		// devices - not anything the contact is doing.
		state, chatStates := msg.chatState()
		if chatStates && !outgoing {
			c.enqueue(ChatStateEvent{From: msg.From.String(), State: state, Groupchat: msg.Type == stanza.GroupChatMessage})
		}

		if msg.Retract != nil {
			c.enqueue(room(MessageEvent{
				ID:        msg.selfID(),
				From:      msg.From.String(),
				SentAt:    sentAt(c.Now(), delays),
				RetractID: msg.Retract.ID,
				Moderated: msg.Retract.Moderated != nil,
				Outgoing:  outgoing,
				To:        msg.To.String(),
			}))
			return
		}

		if msg.Reactions != nil {
			reactions := msg.Reactions.Reactions
			if reactions == nil {
				reactions = []string{} // distinguish "cleared" from "field absent" for callers
			}
			c.enqueue(room(MessageEvent{
				ID:               msg.selfID(),
				From:             msg.From.String(),
				SentAt:           sentAt(c.Now(), delays),
				ReactionTargetID: msg.Reactions.ID,
				Reactions:        reactions,
				Outgoing:         outgoing,
				To:               msg.To.String(),
			}))
			return
		}

		if msg.Encrypted != nil {
			// Its <reply/> and <replace/> are in the envelope; any beside it
			// are ignored (XEP-0420 §10).
			c.enqueue(room(MessageEvent{
				ID:         msg.selfID(),
				From:       msg.From.String(),
				SentAt:     sentAt(c.Now(), delays),
				Encrypted:  msg.Encrypted,
				Outgoing:   outgoing,
				To:         msg.To.String(),
				ChatStates: chatStates,
			}))
			return
		}

		if msg.EncryptedV1 != nil {
			var replyToID, replaceID string
			if msg.Reply != nil {
				replyToID = msg.Reply.ID
			}
			if msg.Replace != nil {
				replaceID = msg.Replace.ID
			}
			c.enqueue(room(MessageEvent{
				ID:          msg.selfID(),
				From:        msg.From.String(),
				SentAt:      sentAt(c.Now(), delays),
				EncryptedV1: msg.EncryptedV1,
				ReplyToID:   replyToID,
				ReplaceID:   replaceID,
				Outgoing:    outgoing,
				To:          msg.To.String(),
				ChatStates:  chatStates,
			}))
			return
		}

		if data := decodeOpenPGP(msg.OpenPGP); data != nil {
			// Its <reply/> and <replace/> are in the payload.
			c.enqueue(room(MessageEvent{
				ID:         msg.selfID(),
				From:       msg.From.String(),
				SentAt:     sentAt(c.Now(), delays),
				OpenPGP:    data,
				Outgoing:   outgoing,
				To:         msg.To.String(),
				ChatStates: chatStates,
			}))
			return
		}

		unreadable := msg.Encryption.unreadable()
		if msg.Body == "" && unreadable == "" {
			return
		}

		body := msg.Body
		var replyToID string
		if msg.Reply != nil {
			replyToID = msg.Reply.ID
			body = stripReplyFallback(body, msg.Fallbacks)
		}
		var replaceID string
		if msg.Replace != nil {
			replaceID = msg.Replace.ID
		}

		var oobURLs []string
		for _, x := range msg.OOB {
			if x.URL != "" {
				oobURLs = append(oobURLs, x.URL)
			}
		}

		c.enqueue(room(MessageEvent{
			ID:         msg.selfID(),
			From:       msg.From.String(),
			Body:       body,
			SentAt:     sentAt(c.Now(), delays),
			ReplaceID:  replaceID,
			ReplyToID:  replyToID,
			OOBURLs:    oobURLs,
			Outgoing:   outgoing,
			To:         msg.To.String(),
			ChatStates: chatStates,
			Unreadable: unreadable,
		}))
	case "presence":
		var p presenceBody
		d := xml.NewTokenDecoder(t)
		_ = d.DecodeElement(&p, start)
		if p.Type == stanza.ErrorPresence {
			c.enqueue(PresenceErrorEvent{From: p.From.String(), Condition: errorCondition(p.Error), Reason: bounceReason(p.Error)})
			return
		}
		if p.MUCUser != nil && (p.Type == stanza.AvailablePresence || p.Type == stanza.UnavailablePresence) {
			c.enqueue(roomPresence(p))
			return
		}
		switch p.Type {
		case stanza.SubscribePresence:
			c.enqueue(SubscriptionRequestEvent{From: p.From.String()})
		case stanza.SubscribedPresence, stanza.UnsubscribePresence, stanza.UnsubscribedPresence, stanza.ProbePresence:
			// Subscription-management and probe/error presence carry no
			// availability information - reporting them as PresenceEvent
			// would misrepresent the contact as offline.
		default:
			c.noteCaps(p.From, p.Type == stanza.AvailablePresence, p.Caps)
			ev := PresenceEvent{
				From:      p.From.String(),
				Available: p.Type == stanza.AvailablePresence,
				Show:      p.Show,
				Caps:      p.Caps,
			}
			if p.VCard != nil && p.VCard.Photo != nil {
				ev.VCardPhoto, ev.VCardPhotoKnown = strings.ToLower(strings.TrimSpace(*p.VCard.Photo)), true
			}
			c.enqueue(ev)
		}
	}
}

// roomInvite is msg as an invitation to a room, mediated by the room or
// direct (XEP-0249).
func (c *Client) roomInvite(msg messageBody) (RoomInviteEvent, bool) {
	if msg.Type == stanza.GroupChatMessage {
		return RoomInviteEvent{}, false // an invitation is to someone, not to a room
	}
	// The room itself sends a mediated one, not someone in it.
	if msg.MUCUser != nil && msg.MUCUser.Invite != nil && msg.From.Resourcepart() == "" {
		ev := RoomInviteEvent{Room: msg.From.Bare().String(), Sender: msg.From.String(), Reason: msg.MUCUser.Invite.Reason, Password: msg.MUCUser.Password, Mediated: true}
		if from, err := jid.Parse(msg.MUCUser.Invite.From); err == nil {
			ev.From = from.Bare().String()
		}
		return ev, true
	}
	if msg.DirectInvite != nil && msg.DirectInvite.JID != "" {
		room, err := jid.Parse(msg.DirectInvite.JID)
		if err != nil {
			return RoomInviteEvent{}, false
		}
		return RoomInviteEvent{
			Room:     room.Bare().String(),
			From:     msg.From.Bare().String(),
			Sender:   msg.From.String(),
			Reason:   msg.DirectInvite.Reason,
			Password: msg.DirectInvite.Password,
		}, true
	}
	return RoomInviteEvent{}, false
}

// errorCondition is e's defined condition, "" for none.
func errorCondition(e *stanzaError) string {
	if e == nil {
		return ""
	}
	return string(e.Condition)
}
