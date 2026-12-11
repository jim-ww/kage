package xmpp

import (
	"encoding/xml"
	"log/slog"

	"mellium.im/xmlstream"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/stanza"
)

// pingName is a XEP-0199 <ping/>.
var pingName = xml.Name{Space: "urn:xmpp:ping", Local: "ping"}

// handlePing answers a XEP-0199 ping: our server and our own account, and
// those who may see our presence (the receipt policy, see
// SetReceiptPolicy), get a pong; anyone else service-unavailable, as if
// we weren't here (§9).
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
