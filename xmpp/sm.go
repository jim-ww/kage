package xmpp

import (
	"context"
	"encoding/xml"
	"errors"
	"log/slog"
	"strconv"
	"sync"

	"mellium.im/xmlstream"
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

	// requestAck asks the server to acknowledge what we sent; called after
	// we send a message, outside the write that sent it.
	requestAck func()
}

func newStreamMgmt(requestAck func()) *streamMgmt {
	sm := &streamMgmt{requestAck: requestAck}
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
	w.s.scan(p)
	w.sm.mu.Unlock()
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
		sm.inOn, sm.outOn, sm.unacked = false, false, nil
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
		if name == "message" && sm.requestAck != nil {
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
// false if it's more than we sent (§5).
func (sm *streamMgmt) ack(h uint32) bool {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	if !sm.outOn {
		return true
	}
	n := h - sm.acked // counts wrap at 2^32 (§4)
	if n > uint32(len(sm.unacked)) {
		return false
	}
	sm.unacked = sm.unacked[n:]
	sm.acked = h
	return true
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
		if !c.sm.ack(h) {
			slog.Warn("server acknowledged more stanzas than were sent; closing the stream", "jid", c.JID.String(), "h", h)
			_, _ = xmlstream.Copy(t, handledCountTooHigh(h))
			go c.Kill()
		}
	case "enabled":
		slog.Debug("stream management enabled", "jid", c.JID.String())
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
	return c.session.Send(ctx, smElement("enable", nil))
}

// requestAck sends an <r/> (§4).
func (c *Client) requestAck() {
	ctx, cancel := context.WithTimeout(context.Background(), closePresenceTimeout)
	defer cancel()
	if err := c.session.Send(ctx, smElement("r", nil)); err != nil {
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
