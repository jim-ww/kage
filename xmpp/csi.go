package xmpp

import (
	"context"
	"encoding/xml"

	"mellium.im/xmlstream"
	"mellium.im/xmpp"
)

const csiNS = "urn:xmpp:csi:0"

// csiFeature notes the server offering Client State Indication (XEP-0352
// §2) in its stream features; nothing is negotiated.
var csiFeature = xmpp.StreamFeature{
	Name:      xml.Name{Space: csiNS, Local: "csi"},
	Necessary: xmpp.Authn,
	Parse: func(_ context.Context, d *xml.Decoder, _ *xml.StartElement) (bool, any, error) {
		return false, nil, d.Skip()
	},
}

// SetActive tells the server whether anyone is looking at kage (XEP-0352),
// so that while not it can hold back what isn't urgent. A server without
// it isn't told; nor is it told what it was told last. A new stream starts
// active (§3).
func (c *Client) SetActive(ctx context.Context, active bool) error {
	if _, ok := c.session.Feature(csiNS); !ok {
		return nil
	}
	c.csiMu.Lock()
	defer c.csiMu.Unlock()
	if c.csiInactive == !active {
		return nil
	}
	state := "inactive"
	if active {
		state = "active"
	}
	if err := c.session.Send(ctx, xmlstream.Wrap(nil, xml.StartElement{Name: xml.Name{Space: csiNS, Local: state}})); err != nil {
		return err
	}
	c.csiInactive = !active
	return nil
}
