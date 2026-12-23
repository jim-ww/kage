package xmpp

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"mellium.im/xmpp/stanza"
)

// messageBody is a <message/> stanza carrying a <body/> and the optional
// XEP-0308 (correction) / XEP-0461 (reply) elements, used both for sending
// and for decoding incoming stanzas.
type messageBody struct {
	stanza.Message
	Error       *stanzaError          `xml:"jabber:client error"`
	Body        string                `xml:"body,omitempty"`
	Replace     *replaceElem          `xml:"urn:xmpp:message-correct:0 replace"`
	Reply       *replyElem            `xml:"urn:xmpp:reply:0 reply"`
	Retract     *retractElem          `xml:"urn:xmpp:message-retract:1 retract"`
	Reactions   *reactionsElem        `xml:"urn:xmpp:reactions:0 reactions"`
	Fallbacks   []fallbackElem        `xml:"urn:xmpp:fallback:0 fallback"`
	Unstyled    *struct{}             `xml:"urn:xmpp:styling:0 unstyled"`
	Encrypted   *OmemoEncryptedElem   `xml:"urn:xmpp:omemo:2 encrypted"`
	EncryptedV1 *OmemoEncryptedElemV1 `xml:"eu.siacs.conversations.axolotl encrypted"`
	OpenPGP     *openPGPElem          `xml:"urn:xmpp:openpgp:0 openpgp"`
	// Encryption says what the message is encrypted with (XEP-0380).
	Encryption  *emeElem         `xml:"urn:xmpp:eme:0 encryption"`
	MAMResult   *mamResultElem   `xml:"urn:xmpp:mam:2 result"`
	PubsubEvent *pubsubEventElem `xml:"http://jabber.org/protocol/pubsub#event event"`

	// Subject is a room's subject (XEP-0045 §8.1); a pointer, as an empty
	// one clears it.
	Subject *string `xml:"subject"`
	// Thread makes a message with a subject a message, not a subject change.
	Thread string `xml:"thread,omitempty"`
	// MUCUser marks a message from a room's occupant sent privately, or
	// carries a mediated invitation (XEP-0045).
	MUCUser *mucInviteElem `xml:"http://jabber.org/protocol/muc#user x"`
	// OccupantID is the room's id for the sender (XEP-0421).
	OccupantID *occupantIDElem `xml:"urn:xmpp:occupant-id:0 occupant-id"`
	// DirectInvite is a XEP-0249 invitation.
	DirectInvite *directInviteElem `xml:"jabber:x:conference x"`
	// Form is a data form (XEP-0004) the message carries, like a room's
	// voice request for its moderators.
	Form *messageForm `xml:"jabber:x:data x"`

	// OriginID/StanzaIDs are XEP-0359 - see their type docs.
	OriginID  *originIDElem  `xml:"urn:xmpp:sid:0 origin-id"`
	StanzaIDs []stanzaIDElem `xml:"urn:xmpp:sid:0 stanza-id"`

	// OOB marks URLs as files rather than links (XEP-0066).
	OOB []oobElem `xml:"jabber:x:oob x"`

	// Delay is XEP-0203: when a message held on to on its way was sent.
	Delay []delayElem `xml:"urn:xmpp:delay delay"`

	// Store asks servers to archive a message they might not otherwise,
	// having no <body/> or only a fallback one (XEP-0334).
	Store *struct{} `xml:"urn:xmpp:hints store"`

	// XEP-0353 call ringing, received; at most one set. Sent with jmiMessage.
	JMIPropose *jmiProposeElem `xml:"urn:xmpp:jingle-message:0 propose"`
	JMIRinging *jmiIDElem      `xml:"urn:xmpp:jingle-message:0 ringing"`
	JMIProceed *jmiIDElem      `xml:"urn:xmpp:jingle-message:0 proceed"`
	JMIReject  *jmiReasonElem  `xml:"urn:xmpp:jingle-message:0 reject"`
	JMIAccept  *jmiIDElem      `xml:"urn:xmpp:jingle-message:0 accept"`
	JMIRetract *jmiReasonElem  `xml:"urn:xmpp:jingle-message:0 retract"`
	JMIFinish  *jmiReasonElem  `xml:"urn:xmpp:jingle-message:0 finish"`

	// XEP-0184 message delivery receipts: Request marks an outgoing message
	// as wanting a receipt; Received is the receipt itself, naming the id of
	// the message it acknowledges.
	Request  *struct{}    `xml:"urn:xmpp:receipts request"`
	Received *receiptElem `xml:"urn:xmpp:receipts received"`

	// Carbons (XEP-0280), at most one set; handleStanza decodes the message
	// inside.
	CarbonReceived *carbonElem `xml:"urn:xmpp:carbons:2 received"`
	CarbonSent     *carbonElem `xml:"urn:xmpp:carbons:2 sent"`

	// XEP-0085 chat state, at most one set: encoding/xml matches fixed names.
	Active    *struct{} `xml:"http://jabber.org/protocol/chatstates active"`
	Composing *struct{} `xml:"http://jabber.org/protocol/chatstates composing"`
	Paused    *struct{} `xml:"http://jabber.org/protocol/chatstates paused"`
	Inactive  *struct{} `xml:"http://jabber.org/protocol/chatstates inactive"`
	Gone      *struct{} `xml:"http://jabber.org/protocol/chatstates gone"`
}

// ChatState is a XEP-0085 chat state notification value.
type ChatState int

// ChatState values, per XEP-0085.
const (
	ChatStateActive ChatState = iota
	ChatStateComposing
	ChatStatePaused
	ChatStateInactive
	ChatStateGone
)

// selfID is the ID replies and corrections refer to the message by: its
// origin-id (XEP-0359), stable across carbons and archives, else its id.
func (m messageBody) selfID() string {
	if m.OriginID != nil && m.OriginID.ID != "" {
		return m.OriginID.ID
	}
	return m.ID
}

// chatState reports the chat state carried by msg, if any.
func (m messageBody) chatState() (ChatState, bool) {
	switch {
	case m.Composing != nil:
		return ChatStateComposing, true
	case m.Paused != nil:
		return ChatStatePaused, true
	case m.Inactive != nil:
		return ChatStateInactive, true
	case m.Gone != nil:
		return ChatStateGone, true
	case m.Active != nil:
		return ChatStateActive, true
	default:
		return ChatStateActive, false
	}
}

// bounceReason renders a bounced message's error for a person: its
// condition, and the server's text explaining it when there is one.
func bounceReason(e *stanzaError) string {
	if e == nil || e.Condition == "" {
		return "undeliverable"
	}
	if e.Blocked {
		return "you blocked them"
	}
	reason := strings.ReplaceAll(string(e.Condition), "-", " ")
	for _, text := range e.Text {
		if text != "" {
			return reason + ": " + text
		}
	}
	return reason
}

// setChatState sets the one pointer field on m corresponding to state.
func (m *messageBody) setChatState(state ChatState) {
	switch state {
	case ChatStateComposing:
		m.Composing = &struct{}{}
	case ChatStatePaused:
		m.Paused = &struct{}{}
	case ChatStateInactive:
		m.Inactive = &struct{}{}
	case ChatStateGone:
		m.Gone = &struct{}{}
	default:
		m.Active = &struct{}{}
	}
}

// carbonElem is XEP-0280's <received/>/<sent/> wrapper: a <forwarded/>
// (XEP-0297) holding the original <message/> another of our resources
// sent or received.
type carbonElem struct {
	Forwarded struct {
		Delay   []delayElem `xml:"urn:xmpp:delay delay"`
		Message messageBody `xml:"jabber:client message"`
	} `xml:"urn:xmpp:forward:0 forwarded"`
}

// pubsubEventElem is a PEP push (XEP-0060) for the nodes our caps subscribe
// to (see disco.go): items published or retracted (§7.1.2, §7.2.2), or the
// node purged (§8.5.2) or deleted (§8.4.2). Only the node is decoded: it's
// a cue to re-fetch, and a node gone reads as empty.
type pubsubEventElem struct {
	Items  *pubsubEventNode `xml:"http://jabber.org/protocol/pubsub#event items"`
	Purge  *pubsubEventNode `xml:"http://jabber.org/protocol/pubsub#event purge"`
	Delete *pubsubEventNode `xml:"http://jabber.org/protocol/pubsub#event delete"`
}

type pubsubEventNode struct {
	Node string `xml:"node,attr"`
}

// node is the node the event is about, or "" for none of the above.
func (e *pubsubEventElem) node() string {
	for _, n := range []*pubsubEventNode{e.Items, e.Purge, e.Delete} {
		if n != nil {
			return n.Node
		}
	}
	return ""
}

// reactionsElem is the sender's whole reaction set on message ID
// (XEP-0444), replacing the previous; empty clears it.
type reactionsElem struct {
	ID        string   `xml:"id,attr"`
	Reactions []string `xml:"urn:xmpp:reactions:0 reaction"`
}

// retractElem is XEP-0424: this message retracts an earlier one with this ID.
type retractElem struct {
	ID string `xml:"id,attr"`
	// Moderated is set when a room's moderator retracted it (XEP-0425).
	Moderated *struct{} `xml:"urn:xmpp:message-moderate:1 moderated"`
}

// oobElem is one XEP-0066 <x xmlns='jabber:x:oob'> element.
type oobElem struct {
	URL string `xml:"url"`
}

// retractNS is XEP-0424's namespace.
const retractNS = "urn:xmpp:message-retract:1"

// moderateNS is moderated message retraction (XEP-0425).
const moderateNS = "urn:xmpp:message-moderate:1"

// stylingNS is XEP-0393's namespace.
const stylingNS = "urn:xmpp:styling:0"

const replyNS = "urn:xmpp:reply:0"

// reactionRestrictionsNS is the disco#info form saying which reactions an
// entity takes (XEP-0444 §2.2).
const reactionRestrictionsNS = "urn:xmpp:reactions:0:restrictions"

// receiptsNS is XEP-0184's namespace.
const receiptsNS = "urn:xmpp:receipts"

// receiptElem is XEP-0184: acknowledges receipt of the message with this ID.
type receiptElem struct {
	ID string `xml:"id,attr"`
}

// originIDElem is XEP-0359's origin-id, which unlike id survives relaying.
// Ours equals the stanza id (see Send).
type originIDElem struct {
	ID string `xml:"id,attr"`
}

// sidNS is XEP-0359's namespace.
const sidNS = "urn:xmpp:sid:0"

// stanzaIDElem is XEP-0359's stanza-id, assigned by By.
type stanzaIDElem struct {
	ID string `xml:"id,attr"`
	By string `xml:"by,attr"`
}

// stanzaIDBy is the id by assigned m (XEP-0359), "" if none, or if more
// than one claims to be by's, which a stanza may not carry (§3).
func (m messageBody) stanzaIDBy(by string) string {
	id := ""
	for _, s := range m.StanzaIDs {
		if s.By != by {
			continue
		}
		if id != "" {
			return ""
		}
		id = s.ID
	}
	return id
}

// replaceElem is XEP-0308: this message corrects an earlier one with this ID.
type replaceElem struct {
	ID string `xml:"id,attr"`
}

// replyElem is XEP-0461: this message is a reply to the message with this ID,
// sent to/from To (mirrors the enclosing message's "to", the only JID that
// makes sense in a 1:1 conversation).
type replyElem struct {
	To string `xml:"to,attr"`
	ID string `xml:"id,attr"`
}

// fallbackElem marks the body's fallback text for what For names, replies
// (XEP-0461) and retractions (XEP-0424) among them, in one or more ranges
// (XEP-0428). A message may carry one per feature. One with neither bodies
// nor subjects marks all of the message's body and subject.
type fallbackElem struct {
	For      string             `xml:"for,attr"`
	Bodies   []fallbackBodyElem `xml:"urn:xmpp:fallback:0 body"`
	Subjects []fallbackBodyElem `xml:"urn:xmpp:fallback:0 subject"`
}

// Start/End are pointers because they're optional, each defaulting to
// "start of body"/"end of body" when absent — not to zero.
type fallbackBodyElem struct {
	Start *int `xml:"start,attr,omitempty"`
	End   *int `xml:"end,attr,omitempty"`
}

// presenceBody is a <presence/> stanza carrying an optional <show/> and
// XEP-0115 entity capabilities.
type presenceBody struct {
	stanza.Presence
	Show       string           `xml:"show"`
	Caps       *capsElem        `xml:"http://jabber.org/protocol/caps c"`
	Error      *stanzaError     `xml:"jabber:client error"`
	MUCUser    *mucUserElem     `xml:"http://jabber.org/protocol/muc#user x"`
	OccupantID *occupantIDElem  `xml:"urn:xmpp:occupant-id:0 occupant-id"`
	VCard      *vcardUpdateElem `xml:"vcard-temp:x:update x"`
}

// vcardUpdateElem is XEP-0153's <x/>: the SHA-1 of the sender's vCard
// photo, an empty <photo/> for none, no <photo/> for not saying.
type vcardUpdateElem struct {
	Photo *string `xml:"photo"`
}

// capsElem is XEP-0115's <c/> entity capabilities element.
type capsElem struct {
	Hash string `xml:"hash,attr"`
	Node string `xml:"node,attr"`
	Ver  string `xml:"ver,attr"`
}

// SendOptions carries optional XEP-0308/XEP-0461 wire metadata for Send.
type SendOptions struct {
	// ReplaceID, if set, marks this message as a correction (XEP-0308) of
	// the earlier message with this ID.
	ReplaceID string

	// ReplyToID, if set, marks this message as a reply (XEP-0461) to the
	// message with this ID. QuotedAuthor/QuotedBody build the quoted-text
	// fallback for clients that don't understand XEP-0461.
	ReplyToID    string
	QuotedAuthor string
	QuotedBody   string

	// RetractID, if set, sends a XEP-0424 retraction of the earlier message
	// with this ID instead of a normal message. Mutually exclusive with the
	// other options above.
	RetractID string

	// ReactionTargetID, if set, sends Reactions as our whole set on that
	// message instead (XEP-0444).
	ReactionTargetID string
	Reactions        []string

	// ChatStateActive puts an <active/> chat state on a content message
	// (XEP-0085 §5.3) - which is also how a contact not known to do chat
	// states gets asked whether they do (§5.1). Not on a reaction or a
	// retraction, which are no conversation.
	ChatStateActive bool

	// Encrypted, if set, sends a XEP-0384 <encrypted/> element instead of a
	// plaintext body. Mutually exclusive with the other options above and
	// with EncryptedV1.
	Encrypted *OmemoEncryptedElem

	// EncryptedV1, if set, sends a legacy (eu.siacs.conversations.axolotl)
	// <encrypted/> element instead of a plaintext body. Mutually exclusive
	// with the other options above and with Encrypted.
	EncryptedV1 *OmemoEncryptedElemV1

	// OpenPGP, if set, sends this signed and encrypted <signcrypt/>
	// (XEP-0373 §3.1) instead of a plaintext body. Mutually exclusive with
	// the other options above.
	OpenPGP []byte

	// OOBURLs marks URLs as files (XEP-0066). Never with an encrypted body,
	// beside which they'd leak.
	OOBURLs []string

	// Groupchat sends to a room (XEP-0045), "to" being its bare JID.
	Groupchat bool

	// ReplyToJID is who wrote the message replied to, for XEP-0461's to:
	// in a room, their occupant JID. "" means "to".
	ReplyToJID string

	// MUCPrivate sends privately to an occupant of a room, "to" being their
	// occupant JID, marked so as XEP-0045 §7.5 has it.
	MUCPrivate bool
}

const retractFallbackBody = "This person attempted to retract a previous message, but it's unsupported by your client."

// BuildFallbackQuote renders a reply's fallback quote (XEP-0461): "> "
// lines, the first naming the author.
func BuildFallbackQuote(author, body string) string {
	lines := strings.Split(body, "\n")
	if len(lines) > 0 {
		lines[0] = author + ": " + lines[0]
	}
	for i, l := range lines {
		lines[i] = "> " + l
	}
	return strings.Join(lines, "\n") + "\n"
}

// stripReplyFallback removes every range of body the reply fallbacks among
// fbs mark. Offsets count code points, not bytes (XEP-0426); a range that
// doesn't address body is ignored.
func stripReplyFallback(body string, fbs []fallbackElem) string {
	n := utf8.RuneCountInString(body)
	var drop []bool
	for _, fb := range fbs {
		if fb.For != replyNS {
			continue
		}
		ranges := fb.Bodies
		if len(ranges) == 0 && len(fb.Subjects) == 0 {
			ranges = []fallbackBodyElem{{}}
		}
		for _, r := range ranges {
			start, end := 0, n
			if r.Start != nil {
				start = *r.Start
			}
			if r.End != nil {
				end = *r.End
			}
			if start < 0 || end > n || end < start {
				continue
			}
			if drop == nil {
				drop = make([]bool, n)
			}
			for i := start; i < end; i++ {
				drop[i] = true
			}
		}
	}
	if drop == nil {
		return body
	}
	var b strings.Builder
	i := 0
	for off, r := range body {
		if !drop[i] {
			b.WriteString(body[off : off+utf8.RuneLen(r)])
		}
		i++
	}
	return b.String()
}

// NewID is a new random stanza ID, for a stanza whose answer is waited
// for by it before it's sent.
func NewID() string { return randomID() }

// randomID generates a random stanza ID (128 bits, hex-encoded).
func randomID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand failing means the system RNG is broken; a predictable
		// fallback is still better than crashing message sends over it.
		return fmt.Sprintf("kage-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

// blockingErrorsNS is the application condition of an error for a stanza
// to someone we blocked (XEP-0191 §3.5).
const blockingErrorsNS = "urn:xmpp:blocking:errors"

// stanzaError is an <error/>: the stanza error, and whether it says we
// blocked the recipient, which stanza.Error drops. One with only a legacy
// code (XEP-0086) gets the condition the code stands for, and its text.
type stanzaError struct {
	stanza.Error
	Blocked bool
}

// UnmarshalXML implements xml.Unmarshaler.
func (e *stanzaError) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	toks := []xml.Token{start.Copy()}
	var legacyText strings.Builder
	for depth := 1; depth > 0; {
		tok, err := d.Token()
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.CharData:
			if depth == 1 {
				legacyText.Write(t)
			}
		case xml.StartElement:
			if depth == 1 && t.Name == (xml.Name{Space: blockingErrorsNS, Local: "blocked"}) {
				e.Blocked = true
			}
			depth++
		case xml.EndElement:
			depth--
		}
		toks = append(toks, xml.CopyToken(tok))
	}
	inner := xml.NewTokenDecoder(&tokenSlice{toks: toks})
	if _, err := inner.Token(); err != nil {
		return err
	}
	if err := e.Error.UnmarshalXML(inner, start); err != nil {
		return err
	}
	if e.Condition == "" {
		for _, a := range start.Attr {
			if a.Name.Local == "code" {
				e.Condition = legacyErrorConditions[a.Value]
			}
		}
		if text := strings.TrimSpace(legacyText.String()); e.Condition != "" && text != "" && len(e.Text) == 0 {
			e.Text = map[string]string{"": text}
		}
	}
	return nil
}

// legacyErrorConditions maps legacy error codes to the conditions that
// replaced them (XEP-0086 §3).
var legacyErrorConditions = map[string]stanza.Condition{
	"302": stanza.Redirect,
	"400": stanza.BadRequest,
	"401": stanza.NotAuthorized,
	"402": "payment-required",
	"403": stanza.Forbidden,
	"404": stanza.ItemNotFound,
	"405": stanza.NotAllowed,
	"406": stanza.NotAcceptable,
	"407": stanza.RegistrationRequired,
	"408": stanza.RemoteServerTimeout,
	"409": stanza.Conflict,
	"500": stanza.InternalServerError,
	"501": stanza.FeatureNotImplemented,
	"502": stanza.ServiceUnavailable,
	"503": stanza.ServiceUnavailable,
	"504": stanza.RemoteServerTimeout,
	"510": stanza.ServiceUnavailable,
}

// tokenSlice reads tokens already read.
type tokenSlice struct{ toks []xml.Token }

func (s *tokenSlice) Token() (xml.Token, error) {
	if len(s.toks) == 0 {
		return nil, io.EOF
	}
	tok := s.toks[0]
	s.toks = s.toks[1:]
	return tok, nil
}
