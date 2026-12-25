package xmpp

import (
	"context"
	"encoding/xml"
	"errors"
	"log/slog"
	"time"

	"mellium.im/xmlstream"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/stanza"
	"mellium.im/xmpp/stream"
)

// pingName is a XEP-0199 <ping/>.
var pingName = xml.Name{Space: "urn:xmpp:ping", Local: "ping"}

// handlePing answers a XEP-0199 ping: our server and our own account, and
// those who may see our presence (the receipt policy, see
// SetReceiptPolicy), get a pong; anyone else service-unavailable, as if
// we weren't here (§7).
func (c *Client) handlePing(iq stanza.IQ, t xmlstream.TokenReadEncoder, _ *xml.StartElement) error {
	reply := iq.Result(nil)
	from := iq.From
	ours := from.Equal(jid.JID{}) || from.Equal(c.JID.Domain()) || from.Bare().Equal(c.JID.Bare())
	if !ours && !c.receiptAllowed(from) {
		slog.Debug("not answering a ping", "from", from.String())
		reply = iq.Error(stanza.Error{Type: stanza.Cancel, Condition: stanza.ServiceUnavailable})
	}
	_, err := xmlstream.Copy(t, reply)
	return err
}

// ErrSilent is CheckAlive finding the connection dead (RFC 6120 §4.6.1):
// nothing read from the server, and nothing we wrote acknowledged by it.
var ErrSilent = errors.New("connection silent")

// ErrBrokenStream is CheckAlive finding the stream broken (RFC 6120
// §4.6.2): the server's end of the connection acknowledges what we write,
// but answers nothing.
var ErrBrokenStream = errors.New("stream broken")

// CheckAlive pings the server (XEP-0199) and waits for its answer for as
// long as the connection shows signs of life. It's given up on only once a
// whole silence went by with nothing read from the server and nothing we
// wrote acknowledged: a server slowly reading what we send, or still
// sending us what it had queued, is slow, not gone. Given up on, it's
// ErrBrokenStream if the server acknowledged all we wrote, else ErrSilent.
func (c *Client) CheckAlive(ctx context.Context, silence time.Duration) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	answered := make(chan error, 1)
	go func() { answered <- c.Ping(ctx) }()
	err := waitAlive(ctx, answered, c.traffic.moved, silence)
	if errors.Is(err, ErrSilent) {
		if acked, _ := c.traffic.allAcked(); acked {
			return ErrBrokenStream
		}
	}
	return err
}

// EndBroken ends a broken stream (see ErrBrokenStream) with a
// <connection-timeout/> stream error (RFC 6120 §4.6.2, §4.9.3.4), then
// closes the connection. Like Kill, it isn't marked closed on purpose, so
// it's reconnected.
func (c *Client) EndBroken() {
	// Killed if the write gets stuck, even waiting its turn to write.
	stuck := time.AfterFunc(endBrokenTimeout, c.Kill)
	defer stuck.Stop()
	if err := c.session.Send(context.Background(), stream.ConnectionTimeout.TokenReader()); err != nil {
		slog.Debug("sending connection-timeout stream error", "jid", c.JID.String(), "err", err)
	} else if err := c.session.Close(); err != nil {
		slog.Debug("closing a broken stream", "jid", c.JID.String(), "err", err)
	}
	c.Kill()
}

// endBrokenTimeout bounds how long EndBroken tries writing to the stream.
const endBrokenTimeout = 2 * time.Second

// waitAlive waits for answered, or ErrSilent once moved hasn't changed for
// a whole silence.
func waitAlive(ctx context.Context, answered <-chan error, moved func() int64, silence time.Duration) error {
	tick := time.NewTicker(silence)
	defer tick.Stop()
	last := moved()
	for {
		select {
		case err := <-answered:
			return err
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
			now := moved()
			if now == last {
				return ErrSilent
			}
			last = now
		}
	}
}
