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

// ErrSilent is CheckAlive finding the connection silent: nothing read from
// the server, and nothing we write moving.
var ErrSilent = errors.New("connection silent")

// CheckAlive pings the server (XEP-0199) and waits for its answer for as
// long as the connection shows signs of life. It's taken for dead (RFC 6120
// §4.6.1) only once a whole silence went by with nothing read from the
// server and nothing we write moving on: a server slowly reading what we
// send, or still sending us what it had queued, is slow, not gone.
func (c *Client) CheckAlive(ctx context.Context, silence time.Duration) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	answered := make(chan error, 1)
	go func() { answered <- c.Ping(ctx) }()
	return waitAlive(ctx, answered, c.traffic.moved, silence)
}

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
