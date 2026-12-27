package xmpp

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"sync"
	"time"

	"mellium.im/xmlstream"
	"mellium.im/xmpp"
	"mellium.im/xmpp/jid"
)

// smNS is Stream Management's (XEP-0198).
const smNS = "urn:xmpp:sm:3"

// streamMgmt counts the stanzas each way on a stream with Stream Management
// enabled (XEP-0198 §4), from the stream's raw XML as it's read and written:
// mellium hands some stanzas (answers to our IQs) to their waiters without
// them ever reaching our handler, so they can't be counted there.
type streamMgmt struct {
	mu sync.Mutex

	in, out xmlScanner

	// outOn: counting ours, from our <enable/>; inOn: theirs, from their
	// <enabled/>. A <failed/> turns both off.
	outOn, inOn bool

	// received is how many stanzas the server sent since <enabled/>;
	// atRequest, what it was at each <r/> read but not yet answered,
	// oldest first: stanzas are read ahead of being handled, so the count
	// when an <r/> is handled may already include ones after it.
	received  uint32
	atRequest []uint32

	// acked is the last count of ours the server acknowledged; unacked,
	// what we sent since, oldest first.
	acked   uint32
	unacked [][]byte

	// id is the stream's SM-ID if the server lets it be resumed (§5), and
	// bound the address it was bound to; resumed is set once a stream was.
	id      string
	bound   jid.JID
	resumed bool

	// lost is what the previous stream sent that its server hadn't
	// acknowledged, oldest first, while it's unknown whether this one
	// resumes it, and kept if it doesn't (see Client.Unacked); lostAcked,
	// that stream's last acknowledged count.
	lost      [][]byte
	lostAcked uint32

	// handledAtConnect is what of ours the previous stream's server said,
	// resuming it or not, it had handled.
	handledAtConnect [][]byte

	// requestAck asks the server to acknowledge what we sent; called after
	// we send a message, outside the write that sent it. Not while
	// resuming, whose resend asks once itself: the Client has no session
	// to send it on until negotiation is done.
	requestAck func()
	resuming   bool
}

// newStreamMgmt starts counting a new stream, which resumes prev's if it can
// be resumed.
func newStreamMgmt(requestAck func(), prev *streamMgmt) *streamMgmt {
	sm := &streamMgmt{requestAck: requestAck}
	if prev != nil {
		prev.mu.Lock()
		if prev.id != "" {
			sm.id, sm.bound = prev.id, prev.bound
			sm.inOn, sm.received = true, prev.received
			sm.outOn, sm.acked, sm.unacked = true, prev.acked, prev.unacked
		}
		sm.lost, sm.lostAcked = prev.unacked, prev.acked
		prev.mu.Unlock()
	}
	sm.in.element = sm.read
	sm.out.element = sm.wrote
	sm.out.capture = true
	return sm
}

// inTee and outTee are the session's TeeIn and TeeOut.
func (sm *streamMgmt) inTee() teeWriter  { return teeWriter{sm, &sm.in} }
func (sm *streamMgmt) outTee() teeWriter { return teeWriter{sm, &sm.out} }

type teeWriter struct {
	sm *streamMgmt
	s  *xmlScanner
}

func (w teeWriter) Write(p []byte) (int, error) {
	w.sm.mu.Lock()
	defer w.sm.mu.Unlock()
	w.s.scan(p)
	return len(p), nil
}

// read is a top-level element read from the server; under mu.
func (sm *streamMgmt) read(name string, _ []byte) {
	switch name {
	case "message", "presence", "iq":
		if sm.inOn {
			sm.received++
		}
	case "r":
		if sm.inOn {
			sm.atRequest = append(sm.atRequest, sm.received)
		}
	case "enabled":
		sm.inOn, sm.received, sm.atRequest = true, 0, nil
	case "failed":
		sm.inOn, sm.outOn, sm.unacked, sm.id = false, false, nil, ""
	}
}

// wrote is a top-level element we wrote; under mu.
func (sm *streamMgmt) wrote(name string, raw []byte) {
	switch name {
	case "message", "presence", "iq":
		if !sm.outOn {
			return
		}
		sm.unacked = append(sm.unacked, raw)
		if name == "message" && sm.requestAck != nil && !sm.resuming {
			go sm.requestAck()
		}
	case "enable":
		sm.outOn, sm.acked, sm.unacked = true, 0, nil
	}
}

// handled is what to acknowledge for the oldest <r/> not yet answered.
func (sm *streamMgmt) handled() (uint32, bool) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	if !sm.inOn || len(sm.atRequest) == 0 {
		return 0, false
	}
	h := sm.atRequest[0]
	sm.atRequest = sm.atRequest[1:]
	return h, true
}

// receivedCount is what to acknowledge without being asked.
func (sm *streamMgmt) receivedCount() (uint32, bool) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	return sm.received, sm.inOn
}

// ack takes the server's count of our stanzas it handled (an <a/>'s h),
// and returns the ones that count newly covers; false if it's more than we
// sent (§5).
func (sm *streamMgmt) ack(h uint32) ([][]byte, bool) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	if !sm.outOn {
		return nil, true
	}
	n := h - sm.acked // counts wrap at 2^32 (§4)
	if n > uint32(len(sm.unacked)) {
		return nil, false
	}
	handled := sm.unacked[:n]
	sm.unacked = sm.unacked[n:]
	sm.acked = h
	return handled, true
}

// takeHandledAtConnect is what of ours the previous stream's server said
// it had handled, once.
func (sm *streamMgmt) takeHandledAtConnect() [][]byte {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	handled := sm.handledAtConnect
	sm.handledAtConnect = nil
	return handled
}

// handleStreamMgmt acts on a Stream Management element from the server.
func (c *Client) handleStreamMgmt(t xmlstream.TokenReadEncoder, start *xml.StartElement) {
	switch start.Name.Local {
	case "r":
		if h, ok := c.sm.handled(); ok {
			if _, err := xmlstream.Copy(t, ackElement(h)); err != nil {
				slog.Debug("acknowledging stanzas", "jid", c.JID.String(), "err", err)
			}
		}
	case "a":
		h, err := ackCount(start)
		if err != nil {
			slog.Debug("reading a stream management ack", "jid", c.JID.String(), "err", err)
			return
		}
		handled, ok := c.sm.ack(h)
		if !ok {
			slog.Warn("server acknowledged more stanzas than were sent; closing the stream", "jid", c.JID.String(), "h", h)
			_, _ = xmlstream.Copy(t, handledCountTooHigh(h))
			go c.Kill()
			return
		}
		if msgs := messagesIn(handled); len(msgs) > 0 {
			c.enqueue(MessagesHandledEvent{Messages: msgs})
		}
	case "enabled":
		var id string
		resume := false
		for _, at := range start.Attr {
			switch at.Name.Local {
			case "id":
				id = at.Value
			case "resume":
				resume = at.Value == "true" || at.Value == "1"
			}
		}
		if !resume {
			id = ""
		}
		c.sm.mu.Lock()
		c.sm.id, c.sm.bound = id, c.session.LocalAddr()
		c.sm.mu.Unlock()
		slog.Debug("stream management enabled", "jid", c.JID.String(), "resumable", id != "")
	case "failed":
		slog.Debug("enabling stream management failed", "jid", c.JID.String())
	}
}

// ackCount is an <a/>'s h, which it must have (§4).
func ackCount(start *xml.StartElement) (uint32, error) {
	for _, at := range start.Attr {
		if at.Name.Local == "h" {
			n, err := strconv.ParseUint(at.Value, 10, 32)
			return uint32(n), err
		}
	}
	return 0, errors.New("no h")
}

// enableStreamMgmt asks for Stream Management (§3) if the server offers it;
// its answer is read with the rest of the stream.
func (c *Client) enableStreamMgmt(ctx context.Context) error {
	if _, ok := c.session.Feature(smNS); !ok {
		return nil
	}
	return c.session.Send(ctx, smElement("enable", []xml.Attr{{Name: xml.Name{Local: "resume"}, Value: "true"}}))
}

// StreamManaged reports whether the server counts what we send (XEP-0198
// §4): if so, a MessagesHandledEvent tells when it handled a message.
func (c *Client) StreamManaged() bool {
	if c.sm == nil {
		return false
	}
	c.sm.mu.Lock()
	defer c.sm.mu.Unlock()
	return c.sm.outOn
}

// Resumable reports whether the server would let this stream be resumed
// after it breaks (XEP-0198 §5).
func (c *Client) Resumable() bool {
	if c.sm == nil {
		return false
	}
	c.sm.mu.Lock()
	defer c.sm.mu.Unlock()
	return c.sm.id != ""
}

// Resumed reports whether this stream carries on a broken one (XEP-0198 §5):
// the server kept its roster, presence and rooms, and resent what it hadn't
// had acknowledged, as kage did.
func (c *Client) Resumed() bool {
	if c.sm == nil {
		return false
	}
	c.sm.mu.Lock()
	defer c.sm.mu.Unlock()
	return c.sm.resumed
}

// resumeFeature resumes the stream sm carries on (§5), in place of binding
// a resource: it's negotiated first, being optional, and then bindFeature
// finds the stream ready.
func resumeFeature(sm *streamMgmt) xmpp.StreamFeature {
	return xmpp.StreamFeature{
		Name:      xml.Name{Space: smNS, Local: "sm"},
		Necessary: xmpp.Authn,
		Parse: func(_ context.Context, d *xml.Decoder, _ *xml.StartElement) (bool, any, error) {
			return false, nil, d.Skip()
		},
		Negotiate: func(ctx context.Context, s *xmpp.Session, _ any) (xmpp.SessionState, io.ReadWriter, error) {
			sm.mu.Lock()
			id, h, bound := sm.id, sm.received, sm.bound
			sm.mu.Unlock()
			if id == "" {
				return 0, nil, nil
			}
			w := s.TokenWriter()
			_, err := xmlstream.Copy(w, smElement("resume", []xml.Attr{
				{Name: xml.Name{Local: "previd"}, Value: id},
				{Name: xml.Name{Local: "h"}, Value: strconv.FormatUint(uint64(h), 10)},
			}))
			if err == nil {
				err = w.Close()
			}
			if err != nil {
				return 0, nil, err
			}
			start, err := nextStart(s)
			if err != nil {
				return 0, nil, err
			}
			switch {
			case start.Name.Space == smNS && start.Name.Local == "resumed":
				h, err := ackCount(&start)
				if err != nil {
					return 0, nil, fmt.Errorf("reading <resumed/>: %w", err)
				}
				resend, ok := sm.resume(h)
				if !ok {
					return 0, nil, fmt.Errorf("server resumed with %d of our stanzas handled, more than were sent", h)
				}
				s.UpdateAddr(bound)
				// Ours it didn't get, in order, counted anew as they go.
				if err := resendOnResume(s, sm, resend); err != nil {
					return 0, nil, err
				}
				return xmpp.Ready, nil, nil
			case start.Name.Space == smNS && start.Name.Local == "failed":
				slog.Debug("stream not resumed", "jid", bound.String())
				// What it says the old stream's server handled of ours
				// isn't lost (§5).
				if h, err := ackCount(&start); err == nil {
					sm.handledBeforeFailure(h)
				}
				return 0, nil, nil
			}
			return 0, nil, fmt.Errorf("unexpected %s answering <resume/>", start.Name.Local)
		},
	}
}

// resendOnResume writes what the resumed stream's server didn't get of
// ours to s, then asks it to acknowledge them (§4).
func resendOnResume(s *xmpp.Session, sm *streamMgmt, resend [][]byte) error {
	if len(resend) == 0 {
		return nil
	}
	sm.mu.Lock()
	sm.resuming = true
	sm.mu.Unlock()
	defer func() {
		sm.mu.Lock()
		sm.resuming = false
		sm.mu.Unlock()
	}()
	for _, raw := range resend {
		if _, err := s.Conn().Write(raw); err != nil {
			return err
		}
	}
	w := s.TokenWriter()
	if _, err := xmlstream.Copy(w, smElement("r", nil)); err != nil {
		w.Close()
		return err
	}
	return w.Close()
}

// nextStart is the next element the server sends during negotiation, read
// whole.
func nextStart(s *xmpp.Session) (xml.StartElement, error) {
	r := s.TokenReader()
	defer r.Close()
	d := xml.NewTokenDecoder(r)
	for {
		tok, err := d.Token()
		if err != nil {
			return xml.StartElement{}, err
		}
		if start, ok := tok.(xml.StartElement); ok {
			return start, d.Skip()
		}
	}
}

// resume takes the server's count of our stanzas it handled before the
// stream broke, and returns the rest to resend; false if it's more than
// we sent.
func (sm *streamMgmt) resume(h uint32) ([][]byte, bool) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	n := h - sm.acked
	if n > uint32(len(sm.unacked)) {
		sm.id = ""
		return nil, false
	}
	resend := sm.unacked[n:]
	sm.handledAtConnect = sm.unacked[:n]
	sm.acked, sm.unacked, sm.resumed, sm.lost = h, nil, true, nil
	return resend, true
}

// handledBeforeFailure takes the count of ours the server handled before
// the stream it refused to resume broke.
func (sm *streamMgmt) handledBeforeFailure(h uint32) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	if n := h - sm.lostAcked; n <= uint32(len(sm.lost)) {
		sm.handledAtConnect = sm.lost[:n]
		sm.lost, sm.lostAcked = sm.lost[n:], h
	}
}

// SentMessage is a message of ours as it was written to the stream.
type SentMessage struct {
	To, ID, Type string
	raw          []byte
}

// Unacked is the messages prev's stream sent that its server never
// acknowledged, when this stream didn't resume it: each was maybe never
// delivered (XEP-0198 §4). Resend puts one on this stream as it was.
func (c *Client) Unacked() []SentMessage {
	if c.sm == nil {
		return nil
	}
	c.sm.mu.Lock()
	lost := c.sm.lost
	c.sm.mu.Unlock()
	return messagesIn(lost)
}

// messagesIn is the messages among raw stanzas.
func messagesIn(raws [][]byte) []SentMessage {
	var out []SentMessage
	for _, raw := range raws {
		start, ok := rawStart(raw)
		if !ok || start.Name.Local != "message" {
			continue
		}
		m := SentMessage{raw: raw}
		for _, a := range start.Attr {
			switch a.Name.Local {
			case "to":
				m.To = a.Value
			case "id":
				m.ID = a.Value
			case "type":
				m.Type = a.Value
			}
		}
		out = append(out, m)
	}
	return out
}

// rawStart is raw's top-level start element.
func rawStart(raw []byte) (xml.StartElement, bool) {
	d := xml.NewDecoder(bytes.NewReader(raw))
	for {
		tok, err := d.RawToken()
		if err != nil {
			return xml.StartElement{}, false
		}
		if start, ok := tok.(xml.StartElement); ok {
			return start, true
		}
	}
}

// holds reports whether message id waits for the server's acknowledgement.
func (sm *streamMgmt) holds(id string) bool {
	if sm == nil {
		return false
	}
	sm.mu.Lock()
	unacked := slices.Clone(sm.unacked)
	sm.mu.Unlock()
	return slices.ContainsFunc(messagesIn(unacked), func(m SentMessage) bool { return m.ID == id })
}

// AwaitsAck reports whether message id, sent on this stream, still waits for
// the server's acknowledgement.
func (c *Client) AwaitsAck(id string) bool { return c.sm.holds(id) }

// Resend sends m again as it was first sent.
func (c *Client) Resend(m SentMessage) error {
	w := c.session.TokenWriter()
	defer w.Close()
	_, err := c.session.Conn().Write(m.raw)
	return err
}

// bindFeature binds a resource unless the stream was resumed.
func bindFeature() xmpp.StreamFeature {
	f := xmpp.BindResource()
	bind := f.Negotiate
	f.Negotiate = func(ctx context.Context, s *xmpp.Session, data any) (xmpp.SessionState, io.ReadWriter, error) {
		if s.State()&xmpp.Ready != 0 {
			return 0, nil, nil
		}
		return bind(ctx, s, data)
	}
	return f
}

// settlePoll is how often Settle looks whether the server acknowledged
// everything.
const settlePoll = 20 * time.Millisecond

// Settle asks the server to acknowledge what we sent (§4) and waits until
// it has, or the stream or ctx ends, returning the messages it still
// hasn't: before closing, what may never have reached it. Nothing without
// stream management.
func (c *Client) Settle(ctx context.Context) []SentMessage {
	if !c.StreamManaged() {
		return nil
	}
	pending := func() []SentMessage {
		c.sm.mu.Lock()
		defer c.sm.mu.Unlock()
		return messagesIn(c.sm.unacked)
	}
	if len(pending()) == 0 {
		return nil
	}
	go c.requestAck() // a stuck stream mustn't hold this past ctx
	tick := time.NewTicker(settlePoll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return pending()
		case <-c.Done():
			return pending()
		case <-tick.C:
			if left := pending(); len(left) == 0 {
				return nil
			}
		}
	}
}

// requestAck sends an <r/> (§4).
func (c *Client) requestAck() {
	if err := c.session.Send(context.Background(), smElement("r", nil)); err != nil {
		slog.Debug("requesting a stream management ack", "jid", c.JID.String(), "err", err)
	}
}

// sendFinalAck tells the server what we handled before we close the stream,
// so it doesn't resend it elsewhere (§4).
func (c *Client) sendFinalAck(ctx context.Context) {
	h, ok := c.sm.receivedCount()
	if !ok {
		return
	}
	if err := c.session.Send(ctx, ackElement(h)); err != nil {
		slog.Debug("acknowledging stanzas before closing", "jid", c.JID.String(), "err", err)
	}
}

// ackElement is an <a/> acknowledging h stanzas.
func ackElement(h uint32) xml.TokenReader {
	return smElement("a", []xml.Attr{{Name: xml.Name{Local: "h"}, Value: strconv.FormatUint(uint64(h), 10)}})
}

func smElement(name string, attrs []xml.Attr) xml.TokenReader {
	return xmlstream.Wrap(nil, xml.StartElement{Name: xml.Name{Space: smNS, Local: name}, Attr: attrs})
}

// handledCountTooHigh is the stream error for an <a/> acknowledging more
// than was sent (§5).
func handledCountTooHigh(h uint32) xml.TokenReader {
	const streamsNS = "urn:ietf:params:xml:ns:xmpp-streams"
	return xmlstream.Wrap(
		xmlstream.MultiReader(
			xmlstream.Wrap(nil, xml.StartElement{Name: xml.Name{Space: streamsNS, Local: "undefined-condition"}}),
			xmlstream.Wrap(nil, xml.StartElement{Name: xml.Name{Space: smNS, Local: "handled-count-too-high"}, Attr: []xml.Attr{
				{Name: xml.Name{Local: "h"}, Value: strconv.FormatUint(uint64(h), 10)},
			}}),
		),
		xml.StartElement{Name: xml.Name{Space: "http://etherx.jabber.org/streams", Local: "error"}},
	)
}

// xmlScanner follows the depth of an XML stream from its raw bytes and
// reports each element directly inside the stream as it ends, by its local
// name, with its raw bytes if capture is set. It assumes the stream is well
// formed, as the parser reading it has it closed otherwise. A stream header
// starts a new stream, as one does after STARTTLS and SASL.
type xmlScanner struct {
	element func(name string, raw []byte)
	capture bool

	state      scanState
	depth      int
	name       []byte // of the tag being read
	quote      byte
	end        bool   // the tag being read is an end tag
	prev, last byte   // in markup, its last two bytes
	term       string // what ends the markup being read
	top        string // the local name of the element directly inside the stream being read
	raw        []byte // its bytes so far, if capture
}

type scanState uint8

const (
	scanText    scanState = iota
	scanOpen              // after '<'
	scanName              // a tag's name
	scanAttrs             // a start tag past its name
	scanQuote             // an attribute's value
	scanSlash             // '/' in a start tag
	scanMarkup            // <?…?>, <!--…-->, <![CDATA[…]]>
	scanMarkupB           // after "<!"
)

func (s *xmlScanner) scan(p []byte) {
	for _, b := range p {
		if s.capture && (s.depth > 1 || s.depth == 1 && s.state != scanText) {
			s.raw = append(s.raw, b)
		}
		switch s.state {
		case scanText:
			if b == '<' {
				s.state, s.name, s.end = scanOpen, s.name[:0], false
				if s.capture && s.depth == 1 {
					s.raw = append(s.raw[:0], b)
				}
			}
		case scanOpen:
			switch b {
			case '/':
				s.state, s.end = scanName, true
			case '?':
				s.state, s.term, s.prev, s.last = scanMarkup, "?>", 0, 0
			case '!':
				s.state = scanMarkupB
			default:
				s.state, s.name = scanName, append(s.name, b)
			}
		case scanMarkupB:
			s.state, s.term, s.prev, s.last = scanMarkup, ">", 0, b
			switch b {
			case '-':
				s.term = "-->"
			case '[':
				s.term = "]]>"
			}
		case scanMarkup:
			t := s.term
			if b == '>' && (len(t) < 2 || s.last == t[len(t)-2] && (len(t) < 3 || s.prev == t[len(t)-3])) {
				s.state = scanText
				if s.depth <= 1 {
					s.dropRaw()
				}
			}
			s.prev, s.last = s.last, b
		case scanName:
			switch b {
			case '>':
				s.tagEnd(false)
			case '/':
				s.state = scanSlash
			case ' ', '\t', '\r', '\n':
				s.state = scanAttrs
			default:
				s.name = append(s.name, b)
			}
		case scanAttrs:
			switch b {
			case '"', '\'':
				s.state, s.quote = scanQuote, b
			case '/':
				s.state = scanSlash
			case '>':
				s.tagEnd(false)
			}
		case scanQuote:
			if b == s.quote {
				s.state = scanAttrs
			}
		case scanSlash:
			if b == '>' {
				s.tagEnd(true)
			} else {
				s.state = scanAttrs
			}
		}
	}
}

// tagEnd is a tag's '>': selfClosing for "/>".
func (s *xmlScanner) tagEnd(selfClosing bool) {
	s.state = scanText
	name := string(s.name)
	local := name
	for i := len(name) - 1; i >= 0; i-- {
		if name[i] == ':' {
			local = name[i+1:]
			break
		}
	}
	switch {
	case s.end:
		s.depth--
		switch s.depth {
		case 1:
			s.done()
		case 0: // the stream's end
			s.dropRaw()
		}
	case local == "stream" && s.depth <= 1:
		s.depth = 1
		s.dropRaw()
	case selfClosing:
		if s.depth == 1 {
			s.top = local
			s.done()
		}
	default:
		s.depth++
		if s.depth == 2 {
			s.top = local
		}
	}
}

func (s *xmlScanner) done() {
	var raw []byte
	if s.capture {
		raw = append([]byte(nil), s.raw...)
	}
	s.element(s.top, raw)
	s.dropRaw()
}

func (s *xmlScanner) dropRaw() { s.raw = s.raw[:0] }
