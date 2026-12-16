package xmpp

import (
	"context"
	"encoding/xml"
	"fmt"

	"mellium.im/xmlstream"
	"mellium.im/xmpp/stanza"
)

// ChangePassword sets the account's password on the server to password
// (XEP-0077 §3.3). The stream stays logged in.
func (c *Client) ChangePassword(ctx context.Context, password string) error {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	query := xmlstream.Wrap(
		xmlstream.MultiReader(
			xmlstream.Wrap(xmlstream.Token(xml.CharData(c.JID.Localpart())), xml.StartElement{Name: xml.Name{Local: "username"}}),
			xmlstream.Wrap(xmlstream.Token(xml.CharData(password)), xml.StartElement{Name: xml.Name{Local: "password"}}),
		),
		xml.StartElement{Name: xml.Name{Space: registerNS, Local: "query"}},
	)
	if err := c.session.UnmarshalIQElement(ctx, query, stanza.IQ{Type: stanza.SetIQ, To: c.JID.Domain()}, nil); err != nil {
		return fmt.Errorf("changing the password: %w", err)
	}
	return nil
}

// CancelRegistration deletes the account from the server (XEP-0077 §3.2),
// which then ends the stream. The client counts as closed from the start,
// so that end isn't taken for a dropped connection to reconnect.
func (c *Client) CancelRegistration(ctx context.Context) error {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	c.closed.Store(true)
	query := xmlstream.Wrap(
		xmlstream.Wrap(nil, xml.StartElement{Name: xml.Name{Local: "remove"}}),
		xml.StartElement{Name: xml.Name{Space: registerNS, Local: "query"}},
	)
	if err := c.session.UnmarshalIQElement(ctx, query, stanza.IQ{Type: stanza.SetIQ, To: c.JID.Domain()}, nil); err != nil {
		c.closed.Store(false)
		return fmt.Errorf("deleting the account: %w", err)
	}
	return nil
}
