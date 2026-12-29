package xmpp

// Jingle call signaling (XEP-0166, XEP-0167, XEP-0176) and the ringing that
// precedes it (XEP-0353): stanzas only, no call state.

import (
	"context"
	"encoding/xml"
	"fmt"
	"log/slog"
	"time"

	"mellium.im/xmlstream"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/stanza"
)

// XML namespaces used by this file.
const (
	jingleNS        = "urn:xmpp:jingle:1"
	jingleRTPNS     = "urn:xmpp:jingle:apps:rtp:1"
	jingleICEUDPNS  = "urn:xmpp:jingle:transports:ice-udp:1"
	jingleMessageNS = "urn:xmpp:jingle-message:0"
	jingleDTLSNS    = "urn:xmpp:jingle:apps:dtls:0"
	jingleSSMANS    = "urn:xmpp:jingle:apps:rtp:ssma:0"
	jingleGroupNS   = "urn:xmpp:jingle:apps:grouping:0"
)

// JingleMessageNS is the feature of XEP-0353 Jingle Message Initiation.
const JingleMessageNS = jingleMessageNS

// Jingle actions (XEP-0166 §7.2). Only the ones this slice needs to send are
// named as constants; others may still round-trip through JingleIQ.Action
// as a plain string when decoding stanzas we don't originate.
const (
	JingleActionSessionInitiate  = "session-initiate"
	JingleActionSessionAccept    = "session-accept"
	JingleActionSessionTerminate = "session-terminate"
	JingleActionTransportInfo    = "transport-info"

	// ICE restart (XEP-0176 §5.9): transport-replace carries the new
	// transport, transport-accept/-reject answers it.
	JingleActionTransportReplace = "transport-replace"
	JingleActionTransportAccept  = "transport-accept"
	JingleActionTransportReject  = "transport-reject"

	// Adding a content, like video, to a session (XEP-0166 §7.2.2, §7.2.1, §7.2.4).
	JingleActionContentAdd    = "content-add"
	JingleActionContentAccept = "content-accept"
	JingleActionContentReject = "content-reject"

	// JingleActionContentModify (XEP-0166 §7.2.3) changes a content's
	// senders. kage can't, and declines it with an IQ error (see
	// handleJingleIQ).
	JingleActionContentModify = "content-modify"

	// JingleActionContentRemove (XEP-0166 §7.2.5) withdraws a content.
	JingleActionContentRemove = "content-remove"

	// JingleActionSessionInfo (XEP-0166 §7.2.9) carries XEP-0167's
	// informational messages, such as <mute/>.
	JingleActionSessionInfo = "session-info"
)

// jingleActions are every action XEP-0166 §7.2 defines; any other gets
// bad-request.
var jingleActions = map[string]bool{
	"content-accept": true, "content-add": true, "content-modify": true,
	"content-reject": true, "content-remove": true, "description-info": true,
	"security-info": true, "session-accept": true, "session-info": true,
	"session-initiate": true, "session-terminate": true, "transport-accept": true,
	"transport-info": true, "transport-reject": true, "transport-replace": true,
}

// JingleIQ is the <jingle/> payload of a Jingle IQ (XEP-0166). SID is the
// session ID both parties use to correlate all stanzas of one call.
type JingleIQ struct {
	Action    string `xml:"action,attr"`
	SID       string `xml:"sid,attr"`
	Initiator string `xml:"initiator,attr,omitempty"`
	Responder string `xml:"responder,attr,omitempty"`
	// Group is the XEP-0338 group of contents, e.g. BUNDLE: those sharing
	// one transport. A content-add and content-accept carry the whole
	// group, the new content included.
	Group    *JingleGroup    `xml:"urn:xmpp:jingle:apps:grouping:0 group"`
	Contents []JingleContent `xml:"content"`
	Reason   *JingleReason   `xml:"reason"`

	// Mute and Unmute are a session-info's XEP-0167 §8.3 messages, Ringing
	// its §8.4 one: the callee is being alerted. Hold puts the call on
	// hold (§8.2); Unhold and Active take it off.
	Mute    *RTPInfo  `xml:"urn:xmpp:jingle:apps:rtp:info:1 mute"`
	Unmute  *RTPInfo  `xml:"urn:xmpp:jingle:apps:rtp:info:1 unmute"`
	Ringing *struct{} `xml:"urn:xmpp:jingle:apps:rtp:info:1 ringing"`
	Hold    *struct{} `xml:"urn:xmpp:jingle:apps:rtp:info:1 hold"`
	Unhold  *struct{} `xml:"urn:xmpp:jingle:apps:rtp:info:1 unhold"`
	Active  *struct{} `xml:"urn:xmpp:jingle:apps:rtp:info:1 active"`

	// Received and Checksum are a file transfer's session-info messages
	// (XEP-0234 §8): the file arrived whole, and its hash.
	Received *FileRef      `xml:"urn:xmpp:jingle:apps:file-transfer:5 received"`
	Checksum *FileChecksum `xml:"urn:xmpp:jingle:apps:file-transfer:5 checksum"`

	// Other is every other child, by name: a session-info's payload we
	// may not understand. Only read, never sent.
	Other []jingleChild `xml:",any"`
}

// jingleChild is a <jingle/> child element, by name only.
type jingleChild struct {
	XMLName xml.Name
}

// JingleGroup is a XEP-0338 <group/>: contents tied together per
// Semantics (RFC 5888), BUNDLE for contents sharing one transport.
type JingleGroup struct {
	Semantics string               `xml:"semantics,attr"`
	Contents  []JingleGroupContent `xml:"content"`
}

// JingleGroupContent names one content of a JingleGroup.
type JingleGroupContent struct {
	Name string `xml:"name,attr"`
}

// RTPInfo names the content a XEP-0167 <mute/> or <unmute/> is about; with
// no name it's about all of them.
type RTPInfo struct {
	Creator string `xml:"creator,attr,omitempty"`
	Name    string `xml:"name,attr,omitempty"`
}

// JingleContent is one <content/> within a Jingle session — for an
// audio-only call there is exactly one, named "audio".
type JingleContent struct {
	Creator     string           `xml:"creator,attr"`
	Name        string           `xml:"name,attr"`
	Senders     string           `xml:"senders,attr,omitempty"`
	Disposition string           `xml:"disposition,attr,omitempty"`
	Description *RTPDescription  `xml:"urn:xmpp:jingle:apps:rtp:1 description"`
	Transport   *ICEUDPTransport `xml:"urn:xmpp:jingle:transports:ice-udp:1 transport"`

	// FileTransfer and IBB are a file transfer's description and
	// transport (XEP-0234, XEP-0261), in place of Description and
	// Transport.
	FileTransfer *FileTransferDescription `xml:"urn:xmpp:jingle:apps:file-transfer:5 description"`
	IBB          *IBBTransport            `xml:"urn:xmpp:jingle:transports:ibb:1 transport"`

	// Security is a file transfer's transport key (XEP-0391).
	Security *JETSecurity `xml:"urn:xmpp:jingle:jet:0 security"`

	// Other is every other child, by name: a description or transport of
	// a kind kage doesn't do. Only read, never sent.
	Other []readOnlyChild `xml:",any"`
}

// readOnlyChild is a child element, by name only, that marshals to
// nothing.
type readOnlyChild struct {
	XMLName xml.Name
}

func (readOnlyChild) MarshalXML(*xml.Encoder, xml.StartElement) error { return nil }

// has reports whether c has a child named local, of any namespace.
func (c JingleContent) has(local string) bool {
	for _, o := range c.Other {
		if o.XMLName.Local == local {
			return true
		}
	}
	return false
}

// malformedInitiate reports whether a session-initiate breaks XEP-0166's
// rules for one (§7.2.10, §7.1): no content, a content without a name,
// creator, description or transport, or none with disposition "session".
func malformedInitiate(jingle JingleIQ) bool {
	if len(jingle.Contents) == 0 {
		return true
	}
	session := false
	for _, ct := range jingle.Contents {
		if ct.Name == "" || (ct.Creator != "initiator" && ct.Creator != "responder") {
			return true
		}
		noDescription := ct.Description == nil && ct.FileTransfer == nil && !ct.has("description")
		noTransport := ct.Transport == nil && ct.IBB == nil && !ct.has("transport")
		if noDescription || noTransport {
			return true
		}
		if ct.Disposition == "" || ct.Disposition == "session" {
			session = true
		}
	}
	return !session
}

// RTPDescription is the XEP-0167 <description/> naming the codec(s) offered
// or accepted for this content.
type RTPDescription struct {
	Media        string           `xml:"media,attr"`
	PayloadTypes []RTPPayloadType `xml:"payload-type"`

	// RTCPMux is SDP's a=rtcp-mux (XEP-0167 §3), which WebRTC requires; a
	// pointer so its absence round-trips.
	RTCPMux *struct{} `xml:"urn:xmpp:jingle:apps:rtp:1 rtcp-mux"`

	// Sources name the content's SSRCs (XEP-0339), telling streams apart,
	// and SourceGroups tie a repair stream's SSRC to the one it repairs
	// (an FID group: RTX retransmissions of the primary stream).
	Sources      []JingleSource      `xml:"urn:xmpp:jingle:apps:rtp:ssma:0 source"`
	SourceGroups []JingleSourceGroup `xml:"urn:xmpp:jingle:apps:rtp:ssma:0 ssrc-group"`

	// Feedback is RTCP feedback (XEP-0293) offered for every payload type
	// alike, SDP's a=rtcp-fb:* lines; RTPPayloadType.Feedback has each
	// one's own. TrrInt likewise.
	Feedback []RTCPFeedback `xml:"urn:xmpp:jingle:apps:rtp:rtcp-fb:0 rtcp-fb"`
	TrrInt   *RTCPTrrInt    `xml:"urn:xmpp:jingle:apps:rtp:rtcp-fb:0 rtcp-fb-trr-int"`

	// HeaderExtensions are the RTP header extensions offered (XEP-0294),
	// SDP's a=extmap lines - e.g. transport-wide sequence numbers, which
	// congestion control's feedback refers to.
	HeaderExtensions []RTPHeaderExtension `xml:"urn:xmpp:jingle:apps:rtp:rtp-hdrext:0 rtp-hdrext"`

	// ExtmapAllowMixed is SDP's a=extmap-allow-mixed (XEP-0294 §3): one-
	// and two-byte header extensions may be mixed in one packet.
	ExtmapAllowMixed *struct{} `xml:"urn:xmpp:jingle:apps:rtp:rtp-hdrext:0 extmap-allow-mixed"`
}

// JingleSource is one XEP-0339 SSMA <source/>, declaring a single SSRC and
// its parameters (just cname, here — enough to identify the stream).
type JingleSource struct {
	SSRC       uint32              `xml:"ssrc,attr"`
	Parameters []JingleSourceParam `xml:"urn:xmpp:jingle:apps:rtp:ssma:0 parameter"`
}

// JingleSourceGroup is a XEP-0339 <ssrc-group/>, SDP's a=ssrc-group:
// Semantics says how its SSRCs relate (FID: the second carries the first's
// retransmissions).
type JingleSourceGroup struct {
	Semantics string            `xml:"semantics,attr"`
	Sources   []JingleSourceRef `xml:"urn:xmpp:jingle:apps:rtp:ssma:0 source"`
}

// JingleSourceRef is one SSRC in a <ssrc-group/>.
type JingleSourceRef struct {
	SSRC uint32 `xml:"ssrc,attr"`
}

// JingleSourceParam is one <parameter/> of a <source/>, e.g. cname.
type JingleSourceParam struct {
	Name  string `xml:"name,attr"`
	Value string `xml:"value,attr,omitempty"`
}

// RTPPayloadType is one negotiable codec (XEP-0167 <payload-type/>), e.g.
// Opus at 48kHz.
type RTPPayloadType struct {
	ID        int    `xml:"id,attr"`
	Name      string `xml:"name,attr"`
	ClockRate int    `xml:"clockrate,attr,omitempty"`
	Channels  int    `xml:"channels,attr,omitempty"`

	// Parameters are the codec's format parameters, SDP's a=fmtp key=value
	// pairs (XEP-0167 §3) - e.g. Opus's useinbandfec=1.
	Parameters []RTPParameter `xml:"urn:xmpp:jingle:apps:rtp:1 parameter"`

	// Feedback is the RTCP feedback (XEP-0293) offered for this payload
	// type, SDP's a=rtcp-fb:<id> lines - e.g. nack, or transport-cc.
	Feedback []RTCPFeedback `xml:"urn:xmpp:jingle:apps:rtp:rtcp-fb:0 rtcp-fb"`
	// TrrInt is the minimal interval between regular RTCP reports, in ms,
	// SDP's a=rtcp-fb:<id> trr-int lines (XEP-0293 §3).
	TrrInt *RTCPTrrInt `xml:"urn:xmpp:jingle:apps:rtp:rtcp-fb:0 rtcp-fb-trr-int"`
}

// RTCPTrrInt is a XEP-0293 <rtcp-fb-trr-int/>.
type RTCPTrrInt struct {
	Value int `xml:"value,attr"`
}

// RTCPFeedback is one XEP-0293 <rtcp-fb/>: a feedback message type, and
// its subtype if it has one (nack pli, ccm fir).
type RTCPFeedback struct {
	Type    string `xml:"type,attr"`
	Subtype string `xml:"subtype,attr,omitempty"`
}

// RTPHeaderExtension is one XEP-0294 <rtp-hdrext/>: the ID packets carry
// the extension under, its URI, and which party sends it (empty: both).
type RTPHeaderExtension struct {
	ID      int    `xml:"id,attr"`
	URI     string `xml:"uri,attr"`
	Senders string `xml:"senders,attr,omitempty"`
}

// RTPParameter is one XEP-0167 <parameter/>, one key=value pair of an SDP
// a=fmtp line.
type RTPParameter struct {
	Name  string `xml:"name,attr"`
	Value string `xml:"value,attr"`
}

// ICEUDPTransport is XEP-0176's <transport/>: ICE credentials and
// candidates; later ones trickle in transport-info IQs.
type ICEUDPTransport struct {
	Ufrag      string         `xml:"ufrag,attr,omitempty"`
	Pwd        string         `xml:"pwd,attr,omitempty"`
	Candidates []ICECandidate `xml:"candidate"`

	// Fingerprint is the DTLS-SRTP fingerprint (XEP-0320), required by
	// WebRTC.
	Fingerprint *DTLSFingerprint `xml:"urn:xmpp:jingle:apps:dtls:0 fingerprint"`

	// SCTPMap is the SCTP port of a file's data channel (XEP-0343).
	SCTPMap *SCTPMap `xml:"urn:xmpp:jingle:transports:dtls-sctp:1 sctpmap"`
}

// DTLSFingerprint is the XEP-0320 <fingerprint/>: the hash of our DTLS
// certificate plus the DTLS role (SDP's a=setup).
type DTLSFingerprint struct {
	Hash  string `xml:"hash,attr"`
	Setup string `xml:"setup,attr,omitempty"`
	Value string `xml:",chardata"`
}

// ICECandidate is one XEP-0176 <candidate/>, mirroring the fields of a
// standard ICE candidate closely enough to translate to/from a
// pion/webrtc.ICECandidate.
type ICECandidate struct {
	Component  int    `xml:"component,attr"`
	Foundation string `xml:"foundation,attr"`
	Generation int    `xml:"generation,attr"`
	ID         string `xml:"id,attr,omitempty"`
	IP         string `xml:"ip,attr"`
	Network    int    `xml:"network,attr"`
	Port       int    `xml:"port,attr"`
	Priority   int    `xml:"priority,attr"`
	Protocol   string `xml:"protocol,attr"`
	Type       string `xml:"type,attr"`

	// RelAddr/RelPort are the reflexive/relayed candidate's base address
	// (SDP's raddr/rport). Absent on host candidates.
	RelAddr string `xml:"rel-addr,attr,omitempty"`
	RelPort int    `xml:"rel-port,attr,omitempty"`
}

// jingleStanza wraps JingleIQ in its IQ envelope for send/decode, same
// embedding shape as messageBody wraps stanza.Message.
type jingleStanza struct {
	stanza.IQ
	Jingle JingleIQ `xml:"urn:xmpp:jingle:1 jingle"`
}

// sendJingleIQ sends a Jingle IQ, without waiting for its answer: an error
// one comes as a JingleErrorEvent.
func (c *Client) sendJingleIQ(ctx context.Context, to string, jingle JingleIQ) error {
	toJID, err := jid.Parse(to)
	if err != nil {
		return fmt.Errorf("parsing recipient %q: %w", to, err)
	}
	iq := jingleStanza{
		IQ:     stanza.IQ{To: toJID, Type: stanza.SetIQ, ID: randomID()},
		Jingle: jingle,
	}
	// Sent without waiting for its answer, which keeps a session's IQs in
	// order; jingleReply takes the answer when it comes.
	c.rememberJingle(iq.ID, toJID.String(), jingle)
	if err := c.session.Encode(ctx, iq); err != nil {
		return fmt.Errorf("sending jingle %s: %w", jingle.Action, err)
	}
	return nil
}

// SendSessionInitiate sends a XEP-0166 session-initiate, the offer. It sets
// Action and Initiator, our full JID (§7.1).
func (c *Client) SendSessionInitiate(ctx context.Context, to string, jingle JingleIQ) error {
	jingle.Action = JingleActionSessionInitiate
	jingle.Initiator = c.FullJID()
	return c.sendJingleIQ(ctx, to, jingle)
}

// SendSessionAccept sends a XEP-0166 session-accept: our answer to an
// incoming session-initiate, naming our chosen codec and transport, and
// us as Responder by full JID (§7.1).
func (c *Client) SendSessionAccept(ctx context.Context, to string, jingle JingleIQ) error {
	jingle.Action = JingleActionSessionAccept
	jingle.Responder = c.FullJID()
	return c.sendJingleIQ(ctx, to, jingle)
}

// SendSessionTerminate ends the Jingle session identified by sid, with an
// optional reason (nil is fine - not every termination needs one).
func (c *Client) SendSessionTerminate(ctx context.Context, to, sid string, reason *JingleReason) error {
	return c.sendJingleIQ(ctx, to, JingleIQ{
		Action: JingleActionSessionTerminate,
		SID:    sid,
		Reason: reason,
	})
}

// SendTransportInfo trickles additional ICE candidates for an
// already-established session (XEP-0176 §5.5).
func (c *Client) SendTransportInfo(ctx context.Context, to, sid string, content JingleContent) error {
	return c.sendJingleIQ(ctx, to, JingleIQ{
		Action:   JingleActionTransportInfo,
		SID:      sid,
		Contents: []JingleContent{content},
	})
}

// SendTransportReplace sends an ICE restart's new transport (XEP-0176
// §5.9); content carries only Transport.
func (c *Client) SendTransportReplace(ctx context.Context, to, sid string, content JingleContent) error {
	return c.sendJingleIQ(ctx, to, JingleIQ{
		Action:   JingleActionTransportReplace,
		SID:      sid,
		Contents: []JingleContent{content},
	})
}

// SendTransportAccept sends a transport-accept (XEP-0166 §7.2.12): our
// answer to a peer's transport-replace (XEP-0176 §5.9), naming our own
// (possibly also-restarted) transport.
func (c *Client) SendTransportAccept(ctx context.Context, to, sid string, content JingleContent) error {
	return c.sendJingleIQ(ctx, to, JingleIQ{
		Action:   JingleActionTransportAccept,
		SID:      sid,
		Contents: []JingleContent{content},
	})
}

// SendTransportReject sends a transport-reject (XEP-0166 §7.2.14): we can't
// or won't go along with the peer's proposed transport restart.
func (c *Client) SendTransportReject(ctx context.Context, to, sid string) error {
	return c.sendJingleIQ(ctx, to, JingleIQ{
		Action: JingleActionTransportReject,
		SID:    sid,
	})
}

// SendContentAdd sends a XEP-0166 content-add of one new content, with the
// group (XEP-0338) it joins, if any.
func (c *Client) SendContentAdd(ctx context.Context, to, sid string, content JingleContent, group *JingleGroup) error {
	return c.sendJingleIQ(ctx, to, JingleIQ{
		Action:   JingleActionContentAdd,
		SID:      sid,
		Group:    group,
		Contents: []JingleContent{content},
	})
}

// SendContentAccept sends a XEP-0166 content-accept: our answer to a peer's
// content-add, naming our own description+transport for that content.
//
// group is the whole group (XEP-0338) we accept it into, if any.
func (c *Client) SendContentAccept(ctx context.Context, to, sid string, content JingleContent, group *JingleGroup) error {
	return c.sendJingleIQ(ctx, to, JingleIQ{
		Action:   JingleActionContentAccept,
		SID:      sid,
		Group:    group,
		Contents: []JingleContent{content},
	})
}

// SendContentReject turns down the peer's content-add of contents, naming
// each by creator and name, with an optional reason.
func (c *Client) SendContentReject(ctx context.Context, to, sid string, contents []JingleContent, reason *JingleReason) error {
	named := make([]JingleContent, len(contents))
	for i, ct := range contents {
		named[i] = JingleContent{Creator: ct.Creator, Name: ct.Name}
	}
	return c.sendJingleIQ(ctx, to, JingleIQ{
		Action:   JingleActionContentReject,
		SID:      sid,
		Contents: named,
		Reason:   reason,
	})
}

// SendContentRemove sends a XEP-0166 content-remove of content, named by
// creator and name.
func (c *Client) SendContentRemove(ctx context.Context, to, sid string, content JingleContent) error {
	return c.sendJingleIQ(ctx, to, JingleIQ{
		Action:   JingleActionContentRemove,
		SID:      sid,
		Contents: []JingleContent{content},
	})
}

// SendMute sends a XEP-0167 <mute/>, or <unmute/>, for one content: we
// stopped, or started again, sending media on it.
func (c *Client) SendMute(ctx context.Context, to, sid string, content RTPInfo, muted bool) error {
	jingle := JingleIQ{Action: JingleActionSessionInfo, SID: sid}
	if muted {
		jingle.Mute = &content
	} else {
		jingle.Unmute = &content
	}
	return c.sendJingleIQ(ctx, to, jingle)
}

// SendRinging sends a XEP-0167 session-info <ringing/>: a session started
// without XEP-0353 is ringing here.
func (c *Client) SendRinging(ctx context.Context, to, sid string) error {
	return c.sendJingleIQ(ctx, to, JingleIQ{Action: JingleActionSessionInfo, SID: sid, Ringing: &struct{}{}})
}

// jmiIDElem is the shape shared by every XEP-0353 element that carries
// nothing but the Jingle session ID.
type jmiIDElem struct {
	ID string `xml:"id,attr"`
}

// jmiReasonElem is a XEP-0353 element ending a call, by session ID, with
// why: <reject/>, <retract/>, <finish/>.
type jmiReasonElem struct {
	ID     string        `xml:"id,attr"`
	Reason *JingleReason `xml:"urn:xmpp:jingle:1 reason,omitempty"`
	// TieBreak marks a <reject/> or <retract/> settling two calls
	// proposed at once (XEP-0353 §4.1).
	TieBreak *struct{} `xml:"urn:xmpp:jingle-message:0 tie-break,omitempty"`
	// Migrated is a <finish/>'s session moved to another (§4.2).
	Migrated *jmiMigrated `xml:"urn:xmpp:jingle-message:0 migrated,omitempty"`
}

// jmiMigrated names the session a finished one moved to.
type jmiMigrated struct {
	To string `xml:"to,attr"`
}

// tieBreakReason is the reason of a tie-break <reject/> or <retract/>.
var tieBreakReason = JingleReason{Condition: ReasonExpired, Text: "Tie-Break"}

// jmiDescription is a <propose/>'s media type (XEP-0353).
type jmiDescription struct {
	Media string `xml:"media,attr"`
}

// jmiProposeElem is the XEP-0353 <propose/> element.
type jmiProposeElem struct {
	ID           string           `xml:"id,attr"`
	Descriptions []jmiDescription `xml:"urn:xmpp:jingle:apps:rtp:1 description"`
}

// jmiMessage is the <message/> wrapper for a single XEP-0353 element. At
// most one field is set per message, same convention as messageBody's chat
// state fields.
type jmiMessage struct {
	stanza.Message
	Store   *struct{}       `xml:"urn:xmpp:hints store"`
	Propose *jmiProposeElem `xml:"urn:xmpp:jingle-message:0 propose"`
	Ringing *jmiIDElem      `xml:"urn:xmpp:jingle-message:0 ringing"`
	Proceed *jmiIDElem      `xml:"urn:xmpp:jingle-message:0 proceed"`
	Reject  *jmiReasonElem  `xml:"urn:xmpp:jingle-message:0 reject"`
	Accept  *jmiIDElem      `xml:"urn:xmpp:jingle-message:0 accept"`
	Retract *jmiReasonElem  `xml:"urn:xmpp:jingle-message:0 retract"`
	Finish  *jmiReasonElem  `xml:"urn:xmpp:jingle-message:0 finish"`
}

// sendJMI sends a XEP-0353 element to "to", as type="chat" with a <store/>
// hint as the XEP requires: otherwise carbons don't copy it to other
// devices, which keep ringing.
func (c *Client) sendJMI(ctx context.Context, to string, build func(*jmiMessage)) error {
	toJID, err := jid.Parse(to)
	if err != nil {
		return fmt.Errorf("parsing recipient %q: %w", to, err)
	}
	msg := jmiMessage{Message: stanza.Message{To: toJID, ID: randomID(), Type: stanza.ChatMessage}, Store: &struct{}{}}
	build(&msg)
	return c.session.Encode(ctx, msg)
}

// ProposeCall sends a XEP-0353 <propose/>, ringing the callee's devices
// before the Jingle session sid. withVideo must match whether the
// session-initiate offers video: peers reject a mismatch.
func (c *Client) ProposeCall(ctx context.Context, to, sid string, withVideo bool) error {
	return c.sendJMI(ctx, to, func(m *jmiMessage) {
		descriptions := []jmiDescription{{Media: "audio"}}
		if withVideo {
			descriptions = append(descriptions, jmiDescription{Media: "video"})
		}
		m.Propose = &jmiProposeElem{ID: sid, Descriptions: descriptions}
	})
}

// RingingCall sends a XEP-0353 <ringing/>, telling the caller that this
// device has alerted the user to the incoming call named by sid.
func (c *Client) RingingCall(ctx context.Context, to, sid string) error {
	return c.sendJMI(ctx, to, func(m *jmiMessage) { m.Ringing = &jmiIDElem{ID: sid} })
}

// ProceedCall sends a XEP-0353 <proceed/>: this device is answering the
// call named by sid, so the caller should begin the full Jingle
// session-initiate exchange with it.
func (c *Client) ProceedCall(ctx context.Context, to, sid string) error {
	return c.sendJMI(ctx, to, func(m *jmiMessage) { m.Proceed = &jmiIDElem{ID: sid} })
}

// RejectCall sends a XEP-0353 <reject/>, declining the call named by sid,
// with why (decline, or busy).
func (c *Client) RejectCall(ctx context.Context, to, sid string, reason JingleReason) error {
	return c.sendJMI(ctx, to, func(m *jmiMessage) { m.Reject = &jmiReasonElem{ID: sid, Reason: &reason} })
}

// AcceptCall sends a XEP-0353 <accept/>, informing our own other devices
// that sid was answered elsewhere so they can stop ringing.
func (c *Client) AcceptCall(ctx context.Context, to, sid string) error {
	return c.sendJMI(ctx, to, func(m *jmiMessage) { m.Accept = &jmiIDElem{ID: sid} })
}

// RetractCall sends a XEP-0353 <retract/>, withdrawing our own earlier
// propose for sid (e.g. the caller hung up before anyone answered), with
// why (cancel).
func (c *Client) RetractCall(ctx context.Context, to, sid string, reason JingleReason) error {
	return c.sendJMI(ctx, to, func(m *jmiMessage) { m.Retract = &jmiReasonElem{ID: sid, Reason: &reason} })
}

// RejectCallTieBreak sends a XEP-0353 <reject/> of the call sid that lost
// to ours, both proposed at once (§4.1).
func (c *Client) RejectCallTieBreak(ctx context.Context, to, sid string) error {
	return c.sendJMI(ctx, to, func(m *jmiMessage) {
		m.Reject = &jmiReasonElem{ID: sid, Reason: &tieBreakReason, TieBreak: &struct{}{}}
	})
}

// RetractCallTieBreak sends a XEP-0353 <retract/> of our call sid that
// lost to the peer's, both proposed at once (§4.1).
func (c *Client) RetractCallTieBreak(ctx context.Context, to, sid string) error {
	return c.sendJMI(ctx, to, func(m *jmiMessage) {
		m.Retract = &jmiReasonElem{ID: sid, Reason: &tieBreakReason, TieBreak: &struct{}{}}
	})
}

// FinishCallMigrated sends a XEP-0353 <finish/> of call sid, which the
// peer replaced with newSID (§4.2).
func (c *Client) FinishCallMigrated(ctx context.Context, to, sid, newSID string) error {
	return c.sendJMI(ctx, to, func(m *jmiMessage) {
		m.Finish = &jmiReasonElem{
			ID:       sid,
			Reason:   &JingleReason{Condition: ReasonExpired, Text: "Session migrated"},
			Migrated: &jmiMigrated{To: newSID},
		}
	})
}

// FinishCall sends a XEP-0353 <finish/> to the peer device of a call that
// got as far as <proceed/>, once it ended: how it went (success,
// connectivity-error), for the devices and archives that only saw the
// messages.
func (c *Client) FinishCall(ctx context.Context, to, sid string, reason JingleReason) error {
	return c.sendJMI(ctx, to, func(m *jmiMessage) { m.Finish = &jmiReasonElem{ID: sid, Reason: &reason} })
}

// --- receive side ---

// JingleEvent is an incoming Jingle IQ, acknowledged already. From is the
// peer's full JID, which the session's stanzas all go to.
type JingleEvent struct {
	From   string
	Jingle JingleIQ
}

func (JingleEvent) isEvent() {}

// JMIAction names which XEP-0353 element a JingleMessageEvent carried.
type JMIAction string

// JMIAction values, one per XEP-0353 element.
const (
	JMIPropose JMIAction = "propose"
	JMIRinging JMIAction = "ringing"
	JMIProceed JMIAction = "proceed"
	JMIReject  JMIAction = "reject"
	JMIAccept  JMIAction = "accept"
	JMIRetract JMIAction = "retract"
	JMIFinish  JMIAction = "finish"
)

// JingleMessageEvent is an incoming XEP-0353 Jingle Message Initiation
// element - the pre-session "ring" exchange. Media is only meaningful for
// JMIPropose, Reason for JMIReject, JMIRetract and JMIFinish (nil if none
// given).
type JingleMessageEvent struct {
	From   string
	SID    string
	Action JMIAction
	Media  string
	Reason *JingleReason
	// Delayed is set when the server held the message back (XEP-0203),
	// e.g. while we were offline; SentAt is then when it was sent.
	Delayed bool
	SentAt  time.Time
}

func (JingleMessageEvent) isEvent() {}

// jingleIQName is the payload the mux matches incoming Jingle IQs on.
var jingleIQName = xml.Name{Space: jingleNS, Local: "jingle"}

// handleJingleIQ acknowledges a Jingle IQ, as XEP-0166 requires before
// acting on it, and emits it as a JingleEvent - unless it gets an error
// instead (XEP-0166 §10): one of a session we don't have with its sender
// (SetJingleCheck decides), an action XEP-0166 doesn't define, a malformed
// session-initiate, one that crossed ours and lost, one out of order, a
// session-info we don't understand, or a content-modify, which kage can't
// do: an error is what peers act on (Conversations then keeps the content
// as it was), while a result reads as accepted.
func (c *Client) handleJingleIQ(iq stanza.IQ, t xmlstream.TokenReadEncoder, start *xml.StartElement) error {
	var jingle JingleIQ
	// Same decode caveat as handleStanza's message path: the stream is
	// already positioned inside start, so DecodeElement reports the closing
	// tag as an "unexpected end element" even on a fully successful decode.
	_ = xml.NewTokenDecoder(t).DecodeElement(&jingle, start)

	var refusal xml.TokenReader
	switch verdict := c.jingleVerdict(iq.From.String(), jingle); {
	case verdict == JingleUnknownSession:
		refusal = jingleErrorReply(iq, stanza.Cancel, stanza.ItemNotFound, "unknown-session")
	case verdict == JingleServiceUnavailable:
		refusal = jingleErrorReply(iq, stanza.Cancel, stanza.ServiceUnavailable, "")
	case !jingleActions[jingle.Action],
		jingle.Action == JingleActionSessionInitiate && malformedInitiate(jingle),
		verdict == JingleBadRequest:
		refusal = jingleErrorReply(iq, stanza.Modify, stanza.BadRequest, "")
	case verdict == JingleTieBreak:
		refusal = jingleErrorReply(iq, stanza.Cancel, stanza.Conflict, "tie-break")
	case verdict == JingleOutOfOrder:
		refusal = jingleErrorReply(iq, stanza.Wait, stanza.UnexpectedRequest, "out-of-order")
	case jingle.Action == JingleActionSessionInfo && unsupportedInfo(jingle):
		refusal = jingleErrorReply(iq, stanza.Modify, stanza.FeatureNotImplemented, "unsupported-info")
	case jingle.Action == JingleActionContentModify:
		refusal = jingleErrorReply(iq, stanza.Cancel, stanza.FeatureNotImplemented, "")
	}
	if refusal != nil {
		slog.Info("refusing jingle iq", "action", jingle.Action, "sid", jingle.SID, "from", iq.From.String())
		if _, err := xmlstream.Copy(t, refusal); err != nil {
			slog.Warn("refusing jingle iq", "action", jingle.Action, "err", err)
		}
		return nil
	}
	if _, err := xmlstream.Copy(t, iq.Result(nil)); err != nil {
		slog.Warn("acknowledging jingle iq", "action", jingle.Action, "err", err)
	}

	c.enqueue(JingleEvent{From: iq.From.String(), Jingle: jingle})
	return nil
}

// jmiEvent maps the one set JMI element on msg (if any) to an event.
func (m messageBody) jmiEvent() (JingleMessageEvent, bool) {
	if m.Type == stanza.GroupChatMessage {
		// Calls are between two: one said to a room would ring everyone in it.
		return JingleMessageEvent{}, false
	}
	ev := JingleMessageEvent{From: m.From.String()}
	switch {
	case m.JMIPropose != nil:
		ev.Action, ev.SID = JMIPropose, m.JMIPropose.ID
		if len(m.JMIPropose.Descriptions) > 0 {
			ev.Media = m.JMIPropose.Descriptions[0].Media
		}
	case m.JMIRinging != nil:
		ev.Action, ev.SID = JMIRinging, m.JMIRinging.ID
	case m.JMIProceed != nil:
		ev.Action, ev.SID = JMIProceed, m.JMIProceed.ID
	case m.JMIReject != nil:
		ev.Action, ev.SID, ev.Reason = JMIReject, m.JMIReject.ID, m.JMIReject.Reason
	case m.JMIAccept != nil:
		ev.Action, ev.SID = JMIAccept, m.JMIAccept.ID
	case m.JMIRetract != nil:
		ev.Action, ev.SID, ev.Reason = JMIRetract, m.JMIRetract.ID, m.JMIRetract.Reason
	case m.JMIFinish != nil:
		ev.Action, ev.SID, ev.Reason = JMIFinish, m.JMIFinish.ID, m.JMIFinish.Reason
	default:
		return JingleMessageEvent{}, false
	}
	return ev, true
}
