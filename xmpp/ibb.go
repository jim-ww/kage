package xmpp

// In-Band Bytestreams (XEP-0047): a stream of bytes carried in IQs through
// the servers, the transport Jingle file transfer always has (XEP-0261).

import (
	"context"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"mellium.im/xmlstream"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/stanza"
)

const ibbNS = "http://jabber.org/protocol/ibb"

// IBBBlockSize is the block size offered, XEP-0047 §5's recommendation.
const IBBBlockSize = 4096

// ibbWindow is how many blocks are sent before waiting for the first one's
// acknowledgement: waiting on each would make every block a round trip
// through both servers.
const ibbWindow = 16

// ibbAckTimeout is how long a block's acknowledgement is waited for.
const ibbAckTimeout = time.Minute

var (
	ibbOpenName  = xml.Name{Space: ibbNS, Local: "open"}
	ibbDataName  = xml.Name{Space: ibbNS, Local: "data"}
	ibbCloseName = xml.Name{Space: ibbNS, Local: "close"}
)

// ibbKey names an incoming bytestream: its sender's full JID and its sid.
type ibbKey struct{ from, sid string }

// ibbIn is an incoming bytestream we expect.
type ibbIn struct {
	blockSize int
	opened    bool
	seq       uint16
	w         io.Writer
	done      chan error
}

// ibbState is the Client's in-band bytestream bookkeeping, ibbMu guarding
// the rest.
type ibbState struct {
	ibbMu   sync.Mutex
	ibbIn   map[ibbKey]*ibbIn
	ibbAcks map[string]ibbAck
}

// ibbAck is a data block we sent, awaiting its answer.
type ibbAck struct {
	to   string
	done chan error
}

// AcceptIBB expects a bytestream sid from the full JID from, of blocks no
// bigger than blockSize, written to w as they arrive. The channel gets nil
// once the sender closes it, or why it broke. Only a stream expected this
// way is taken.
func (c *Client) AcceptIBB(from, sid string, blockSize int, w io.Writer) <-chan error {
	done := make(chan error, 1)
	c.ibbMu.Lock()
	defer c.ibbMu.Unlock()
	if c.ibbIn == nil {
		c.ibbIn = map[ibbKey]*ibbIn{}
	}
	c.ibbIn[ibbKey{from, sid}] = &ibbIn{blockSize: blockSize, w: w, done: done}
	return done
}

// ForgetIBB stops expecting, or taking, bytestream sid from from: what
// comes of it later gets item-not-found.
func (c *Client) ForgetIBB(from, sid string) {
	c.ibbMu.Lock()
	delete(c.ibbIn, ibbKey{from, sid})
	c.ibbMu.Unlock()
}

// finishIBBLocked ends an incoming stream with err. c.ibbMu must be held.
func (c *Client) finishIBBLocked(key ibbKey, in *ibbIn, err error) {
	delete(c.ibbIn, key)
	in.done <- err
}

// ibbPayload is an <open/>, <data/> or <close/>, whichever it is.
type ibbPayload struct {
	SID, Seq, BlockSize, Stanza, Data string
}

// readIBBPayload reads the element start opens from t. Read by hand: a
// decoder over t, which starts inside the element, loses its text.
func readIBBPayload(t xml.TokenReader, start *xml.StartElement) ibbPayload {
	var p ibbPayload
	for _, a := range start.Attr {
		switch a.Name.Local {
		case "sid":
			p.SID = a.Value
		case "seq":
			p.Seq = a.Value
		case "block-size":
			p.BlockSize = a.Value
		case "stanza":
			p.Stanza = a.Value
		}
	}
	var data strings.Builder
	for depth := 0; ; {
		tok, err := t.Token()
		if err != nil {
			break
		}
		switch tok := tok.(type) {
		case xml.StartElement:
			depth++
		case xml.EndElement:
			depth--
		case xml.CharData:
			if depth == 0 {
				data.Write(tok)
			}
		}
		if depth < 0 {
			break
		}
	}
	p.Data = data.String()
	return p
}

// handleIBB answers an incoming <open/>, <data/> or <close/> (XEP-0047 §2):
// an open of a stream nobody expects is not acceptable, a block out of
// sequence, too big or not strictly base64 breaks the stream.
func (c *Client) handleIBB(iq stanza.IQ, t xmlstream.TokenReadEncoder, start *xml.StartElement) error {
	p := readIBBPayload(t, start)
	key := ibbKey{iq.From.String(), p.SID}

	reply := c.ibbAnswer(iq, start.Name.Local, key, p)
	if reply == nil {
		reply = iq.Result(nil)
	}
	_, err := xmlstream.Copy(t, reply)
	return err
}

func (c *Client) ibbAnswer(iq stanza.IQ, action string, key ibbKey, p ibbPayload) xml.TokenReader {
	refuse := func(typ stanza.ErrorType, cond stanza.Condition) xml.TokenReader {
		return iq.Error(stanza.Error{Type: typ, Condition: cond})
	}
	c.ibbMu.Lock()
	defer c.ibbMu.Unlock()
	in := c.ibbIn[key]

	switch action {
	case "open":
		if in == nil || in.opened || p.Stanza != "" && p.Stanza != "iq" {
			return refuse(stanza.Cancel, stanza.NotAcceptable)
		}
		size, err := strconv.Atoi(p.BlockSize)
		if err != nil || size <= 0 {
			return refuse(stanza.Modify, stanza.BadRequest)
		}
		if size > in.blockSize {
			return refuse(stanza.Modify, stanza.ResourceConstraint)
		}
		in.opened, in.blockSize = true, size
		return nil

	case "data":
		if in == nil || !in.opened {
			return refuse(stanza.Cancel, stanza.ItemNotFound)
		}
		seq, err := strconv.ParseUint(p.Seq, 10, 16)
		if err != nil || uint16(seq) != in.seq {
			c.finishIBBLocked(key, in, errors.New("bytestream block out of sequence"))
			return refuse(stanza.Cancel, stanza.UnexpectedRequest)
		}
		block, err := decodeIBB(p.Data)
		if err != nil || len(block) > in.blockSize {
			c.finishIBBLocked(key, in, errors.New("bytestream block malformed"))
			return refuse(stanza.Cancel, stanza.BadRequest)
		}
		if _, err := in.w.Write(block); err != nil {
			c.finishIBBLocked(key, in, err)
			return refuse(stanza.Cancel, stanza.NotAcceptable)
		}
		in.seq++
		return nil

	default: // close
		if in == nil {
			return refuse(stanza.Cancel, stanza.ItemNotFound)
		}
		c.finishIBBLocked(key, in, nil)
		return nil
	}
}

// decodeIBB decodes a block's base64 (RFC 4648 §4), refusing anything
// outside its alphabet, line breaks included, and padding before the end
// (XEP-0047 §6).
func decodeIBB(s string) ([]byte, error) {
	if strings.ContainsAny(s, "\r\n") {
		return nil, errors.New("line break in base64")
	}
	return base64.StdEncoding.Strict().DecodeString(s)
}

// ibbReply takes the answer to a data block we sent, reporting whether iq
// was one.
func (c *Client) ibbReply(t xml.TokenReader, start *xml.StartElement) bool {
	iq, err := stanza.NewIQ(*start)
	if err != nil || (iq.Type != stanza.ResultIQ && iq.Type != stanza.ErrorIQ) {
		return false
	}
	c.ibbMu.Lock()
	ack, ok := c.ibbAcks[iq.ID]
	ok = ok && iq.From.String() == ack.to
	if ok {
		delete(c.ibbAcks, iq.ID)
	}
	c.ibbMu.Unlock()
	if !ok {
		return false
	}
	if iq.Type == stanza.ResultIQ {
		ack.done <- nil
		return true
	}
	var e iqErrorElem
	_ = xml.NewTokenDecoder(t).DecodeElement(&e, start)
	cond := "error"
	for _, ec := range e.Error.Conditions {
		if ec.XMLName.Space == stanza.NSError && ec.XMLName.Local != "text" {
			cond = ec.XMLName.Local
		}
	}
	ack.done <- fmt.Errorf("bytestream block refused: %s", cond)
	return true
}

// SendIBB opens bytestream sid to the full JID to, sends r over it in
// blocks of blockSize, then closes it (XEP-0047). sent, if not nil, is told
// how many bytes have been acknowledged so far.
func (c *Client) SendIBB(ctx context.Context, to, sid string, blockSize int, r io.Reader, sent func(int64)) error {
	toJID, err := jid.Parse(to)
	if err != nil {
		return err
	}
	ctx, cancel := c.bound(ctx)
	defer cancel()

	open := xmlstream.Wrap(nil, xml.StartElement{Name: ibbOpenName, Attr: []xml.Attr{
		{Name: xml.Name{Local: "block-size"}, Value: strconv.Itoa(blockSize)},
		{Name: xml.Name{Local: "sid"}, Value: sid},
		{Name: xml.Name{Local: "stanza"}, Value: "iq"},
	}})
	if err := c.session.UnmarshalIQElement(ctx, open, stanza.IQ{Type: stanza.SetIQ, To: toJID}, nil); err != nil {
		return fmt.Errorf("opening bytestream: %w", err)
	}

	err = c.sendIBBData(ctx, toJID, sid, blockSize, r, sent)
	// Closed even after an error, as XEP-0047 §4 requires on a refused
	// block; an unknown session (they gave up already) closes it as well.
	closeCtx, cancelClose := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancelClose()
	closeEl := xmlstream.Wrap(nil, xml.StartElement{Name: ibbCloseName, Attr: []xml.Attr{{Name: xml.Name{Local: "sid"}, Value: sid}}})
	closeErr := c.session.UnmarshalIQElement(closeCtx, closeEl, stanza.IQ{Type: stanza.SetIQ, To: toJID}, nil)
	if err != nil {
		return err
	}
	if closeErr != nil {
		slog.Debug("closing bytestream", "sid", sid, "err", closeErr)
	}
	return nil
}

func (c *Client) sendIBBData(ctx context.Context, to jid.JID, sid string, blockSize int, r io.Reader, sent func(int64)) error {
	type block struct {
		id   string
		n    int
		done chan error
	}
	var pending []block
	var acked int64
	defer func() {
		c.ibbMu.Lock()
		for _, b := range pending {
			delete(c.ibbAcks, b.id)
		}
		c.ibbMu.Unlock()
	}()
	waitFirst := func() error {
		select {
		case err := <-pending[0].done:
			if err != nil {
				return err
			}
		case <-time.After(ibbAckTimeout):
			return errors.New("bytestream block not acknowledged")
		case <-ctx.Done():
			return ctx.Err()
		}
		acked += int64(pending[0].n)
		pending = pending[1:]
		if sent != nil {
			sent(acked)
		}
		return nil
	}

	buf := make([]byte, blockSize)
	var seq uint16
	for {
		n, readErr := io.ReadFull(r, buf)
		if n > 0 {
			if len(pending) == ibbWindow {
				if err := waitFirst(); err != nil {
					return err
				}
			}
			b := block{id: randomID(), n: n, done: make(chan error, 1)}
			c.ibbMu.Lock()
			if c.ibbAcks == nil {
				c.ibbAcks = map[string]ibbAck{}
			}
			c.ibbAcks[b.id] = ibbAck{to: to.String(), done: b.done}
			c.ibbMu.Unlock()
			pending = append(pending, b)
			data := xmlstream.Wrap(
				xmlstream.Token(xml.CharData(base64.StdEncoding.EncodeToString(buf[:n]))),
				xml.StartElement{Name: ibbDataName, Attr: []xml.Attr{
					{Name: xml.Name{Local: "seq"}, Value: strconv.Itoa(int(seq))},
					{Name: xml.Name{Local: "sid"}, Value: sid},
				}},
			)
			if err := c.session.Send(ctx, stanza.IQ{ID: b.id, Type: stanza.SetIQ, To: to}.Wrap(data)); err != nil {
				return err
			}
			seq++ // wraps to 0 after 65535 (XEP-0047 §2.2)
		}
		if readErr == io.EOF || readErr == io.ErrUnexpectedEOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	for len(pending) > 0 {
		if err := waitFirst(); err != nil {
			return err
		}
	}
	return nil
}
