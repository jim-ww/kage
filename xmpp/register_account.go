package xmpp

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"

	"mellium.im/xmlstream"
	"mellium.im/xmpp/stanza"
)

// ChangePassword sets the account's password on the server to password
// (XEP-0077 §3.3). A server asking for more answers with a form (§3.3.2),
// filled in with the username, password and old password, which old is
// asked for only then. The stream stays logged in.
func (c *Client) ChangePassword(ctx context.Context, password string, old func() (string, error)) error {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	query := xmlstream.Wrap(
		xmlstream.MultiReader(
			xmlstream.Wrap(xmlstream.Token(xml.CharData(c.JID.Localpart())), xml.StartElement{Name: xml.Name{Local: "username"}}),
			xmlstream.Wrap(xmlstream.Token(xml.CharData(password)), xml.StartElement{Name: xml.Name{Local: "password"}}),
		),
		xml.StartElement{Name: xml.Name{Space: registerNS, Local: "query"}},
	)
	form, err := c.registerSetForm(ctx, query)
	if form == nil {
		if err != nil {
			return fmt.Errorf("changing the password: %w", err)
		}
		return nil
	}
	oldPassword, oldErr := old()
	if oldErr != nil {
		return fmt.Errorf("changing the password: the server asks for the old one: %w", oldErr)
	}
	submit, ok := form.submit(map[string]string{
		"username": c.JID.Localpart(), "old_password": oldPassword, "password": password,
	})
	if !ok {
		return fmt.Errorf("changing the password: %w", ErrPasswordFormNeedsMore)
	}
	if err := c.registerSet(ctx, submit); err != nil {
		return fmt.Errorf("changing the password: %w", err)
	}
	return nil
}

// ErrPasswordFormNeedsMore is a server's password change form asking for
// more than the username, the old and the new password (XEP-0077 §3.3.2).
var ErrPasswordFormNeedsMore = errors.New("the server asks for more than the username, the old and the new password")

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
	if err := c.registerSet(ctx, query); err != nil {
		c.closed.Store(false)
		return fmt.Errorf("deleting the account: %w", err)
	}
	return nil
}

// registerSet sends query to the server in a set IQ, returning the error
// it answers with as stanzaError reads it: mellium's decoding leaves one
// given only by an old-style code without a reason (XEP-0086).
func (c *Client) registerSet(ctx context.Context, query xml.TokenReader) error {
	resp, err := c.session.SendIQElement(ctx, query, stanza.IQ{Type: stanza.SetIQ, To: c.JID.Domain()})
	if err != nil {
		return err
	}
	defer resp.Close()
	return iqReplyError(resp)
}

// registerSetForm is registerSet, but also returns the form an error
// reply carries in its query (XEP-0077 §3.3.2), nil if it has none.
func (c *Client) registerSetForm(ctx context.Context, query xml.TokenReader) (*registerForm, error) {
	resp, err := c.session.SendIQElement(ctx, query, stanza.IQ{Type: stanza.SetIQ, To: c.JID.Domain()})
	if err != nil {
		return nil, err
	}
	defer resp.Close()
	var reply registerIQ
	if err := xml.NewTokenDecoder(resp).Decode(&reply); err != nil {
		return nil, err
	}
	if reply.Type != stanza.ErrorIQ {
		return nil, nil
	}
	var replyErr error = stanza.Error{Type: stanza.Cancel, Condition: stanza.UndefinedCondition}
	if reply.Err != nil {
		replyErr = reply.Err.Error
	}
	return reply.Query.Form, replyErr
}

// iqReplyError is the error an IQ reply carries, nil for a result.
func iqReplyError(r xml.TokenReader) error {
	d := xml.NewTokenDecoder(r)
	tok, err := d.Token()
	if err != nil {
		return err
	}
	start, ok := tok.(xml.StartElement)
	if !ok {
		return fmt.Errorf("unexpected %T in the IQ reply", tok)
	}
	var reply struct {
		stanza.IQ
		Err *stanzaError `xml:"error"`
	}
	if err := d.DecodeElement(&reply, &start); err != nil {
		return err
	}
	if reply.Type != stanza.ErrorIQ {
		return nil
	}
	if reply.Err == nil {
		return stanza.Error{Type: stanza.Cancel, Condition: stanza.UndefinedCondition}
	}
	return reply.Err.Error
}
