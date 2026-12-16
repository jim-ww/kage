package xmpp

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"

	"mellium.im/xmlstream"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/stanza"
)

// mucRegisterNS is the FORM_TYPE of a room's registration form (XEP-0045
// §7.10).
const mucRegisterNS = "http://jabber.org/protocol/muc#register"

// RoomRegistration is what a room asks of us to register with it
// (XEP-0045 §7.10): nothing, Registered already, or a form's Fields.
type RoomRegistration struct {
	Registered   bool
	Instructions string
	Fields       []FormField
}

// ErrNoRoomRegistrationForm is a room offering registration without a
// data form, which XEP-0045 requires.
var ErrNoRoomRegistrationForm = errors.New("the room offers no registration form")

// RoomRegistration asks room what registering with it takes.
func (c *Client) RoomRegistration(ctx context.Context, room string) (RoomRegistration, error) {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	to, err := jid.Parse(room)
	if err != nil {
		return RoomRegistration{}, fmt.Errorf("parsing room %q: %w", room, err)
	}
	var resp struct {
		Registered   *struct{} `xml:"jabber:iq:register registered"`
		Instructions string    `xml:"jabber:iq:register instructions"`
		Form         *struct {
			Instructions string      `xml:"jabber:x:data instructions"`
			Fields       []FormField `xml:"jabber:x:data field"`
		} `xml:"jabber:x:data x"`
	}
	query := xmlstream.Wrap(nil, xml.StartElement{Name: xml.Name{Space: registerNS, Local: "query"}})
	if err := c.session.UnmarshalIQElement(ctx, query, stanza.IQ{Type: stanza.GetIQ, To: to.Bare()}, &resp); err != nil {
		return RoomRegistration{}, err
	}
	if resp.Registered != nil {
		return RoomRegistration{Registered: true}, nil
	}
	if resp.Form == nil {
		return RoomRegistration{}, ErrNoRoomRegistrationForm
	}
	instructions := resp.Form.Instructions
	if instructions == "" {
		instructions = resp.Instructions
	}
	return RoomRegistration{Instructions: instructions, Fields: resp.Form.Fields}, nil
}

// RegisterWithRoom submits values for room's registration form, by field.
// The room may still have its admins approve it.
func (c *Client) RegisterWithRoom(ctx context.Context, room string, values map[string]string) error {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	to, err := jid.Parse(room)
	if err != nil {
		return fmt.Errorf("parsing room %q: %w", room, err)
	}
	query := xmlstream.Wrap(submitForm(mucRegisterNS, values), xml.StartElement{Name: xml.Name{Space: registerNS, Local: "query"}})
	return c.session.UnmarshalIQElement(ctx, query, stanza.IQ{Type: stanza.SetIQ, To: to.Bare()}, nil)
}
