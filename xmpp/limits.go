package xmpp

import (
	"context"
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
	"time"

	"mellium.im/xmpp"
)

// limitsNS is Stream Limits Advertisement's (XEP-0478).
const limitsNS = "urn:xmpp:stream-limits:0"

// streamLimits is what the server says it accepts on the stream
// (XEP-0478 §3): zero for what it didn't say.
type streamLimits struct {
	maxBytes    int
	idleSeconds int
}

// limitsFeature reads the limits the server advertises in its stream
// features after authentication, the ones that hold for the session (they
// may differ from those before, §4); nothing is negotiated.
var limitsFeature = xmpp.StreamFeature{
	Name:      xml.Name{Space: limitsNS, Local: "limits"},
	Necessary: xmpp.Authn,
	Parse: func(_ context.Context, d *xml.Decoder, start *xml.StartElement) (bool, any, error) {
		var raw struct {
			MaxBytes    string `xml:"max-bytes"`
			IdleSeconds string `xml:"idle-seconds"`
		}
		if err := d.DecodeElement(&raw, start); err != nil {
			return false, nil, err
		}
		var l streamLimits
		// Unparsable or nonsense values are as good as absent.
		if n, err := strconv.Atoi(strings.TrimSpace(raw.MaxBytes)); err == nil && n > 0 {
			l.maxBytes = n
		}
		if n, err := strconv.Atoi(strings.TrimSpace(raw.IdleSeconds)); err == nil && n > 0 {
			l.idleSeconds = n
		}
		return false, l, nil
	},
}

func (c *Client) limits() streamLimits {
	if c.session == nil {
		return streamLimits{}
	}
	data, ok := c.session.Feature(limitsNS)
	if !ok {
		return streamLimits{}
	}
	l, _ := data.(streamLimits)
	return l
}

// MaxStanzaBytes is the largest stanza the server says it accepts
// (XEP-0478), 0 if it didn't say.
func (c *Client) MaxStanzaBytes() int { return c.limits().maxBytes }

// IdleTimeout is how long the server says it lets us go without sending
// anything before it checks on or ends the stream (XEP-0478), 0 if it
// didn't say.
func (c *Client) IdleTimeout() time.Duration {
	return time.Duration(c.limits().idleSeconds) * time.Second
}

// StanzaTooLargeError is a stanza not sent for being larger than the
// server accepts (XEP-0478 §4).
type StanzaTooLargeError struct{ Size, Max int }

func (e StanzaTooLargeError) Error() string {
	return fmt.Sprintf("%d bytes, over the %d bytes the server accepts", e.Size, e.Max)
}

// stanzaMargin covers what serializing on the stream adds to a stanza
// marshaled on its own (the namespace mellium writes, say).
const stanzaMargin = 128

// checkFits refuses v, a stanza, if serialized it's larger than the server
// accepts: sent anyway, the server would refuse it or end the stream
// (RFC 6120 §13.12).
func (c *Client) checkFits(v any) error {
	return fits(v, c.MaxStanzaBytes())
}

// fits refuses v serialized larger than max; 0 is no limit.
func fits(v any, max int) error {
	if max == 0 {
		return nil
	}
	b, err := xml.Marshal(v)
	if err != nil {
		return err
	}
	if size := len(b) + stanzaMargin; size > max {
		return StanzaTooLargeError{Size: size, Max: max}
	}
	return nil
}
