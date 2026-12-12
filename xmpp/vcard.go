package xmpp

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"strings"

	"mellium.im/xmlstream"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/stanza"
)

const vcardNS = "vcard-temp"

// VCard is what a vcard-temp vCard (XEP-0054) says about someone, the parts
// worth showing. An empty VCard is someone without one.
type VCard struct {
	FullName     string
	Nickname     string
	Birthday     string
	Emails       []string
	Phones       []string
	URLs         []string
	Organization string
	Title        string
	Role         string
	Address      string
	TimeZone     string
	Description  string
}

// vcardXML is the wire shape; every element name is in capitals (§3.1).
type vcardXML struct {
	FN string `xml:"FN"`
	N  struct {
		Family string `xml:"FAMILY"`
		Given  string `xml:"GIVEN"`
		Middle string `xml:"MIDDLE"`
		Prefix string `xml:"PREFIX"`
		Suffix string `xml:"SUFFIX"`
	} `xml:"N"`
	Nickname string   `xml:"NICKNAME"`
	BDay     string   `xml:"BDAY"`
	Emails   []string `xml:"EMAIL>USERID"`
	Phones   []string `xml:"TEL>NUMBER"`
	URLs     []string `xml:"URL"`
	Org      struct {
		Name  string   `xml:"ORGNAME"`
		Units []string `xml:"ORGUNIT"`
	} `xml:"ORG"`
	Title string `xml:"TITLE"`
	Role  string `xml:"ROLE"`
	Adr   []struct {
		Locality string `xml:"LOCALITY"`
		Region   string `xml:"REGION"`
		Country  string `xml:"CTRY"`
	} `xml:"ADR"`
	TZ   string `xml:"TZ"`
	Desc string `xml:"DESC"`
}

// card is what v says, trimmed, with a name from its parts when it has no
// formatted one and the first address that has anything in it.
func (v vcardXML) card() VCard {
	join := func(sep string, parts ...string) string {
		kept := parts[:0:0]
		for _, p := range parts {
			if p = strings.TrimSpace(p); p != "" {
				kept = append(kept, p)
			}
		}
		return strings.Join(kept, sep)
	}
	list := func(in []string) []string {
		var out []string
		for _, s := range in {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	c := VCard{
		FullName:     strings.TrimSpace(v.FN),
		Nickname:     strings.TrimSpace(v.Nickname),
		Birthday:     strings.TrimSpace(v.BDay),
		Emails:       list(v.Emails),
		Phones:       list(v.Phones),
		URLs:         list(v.URLs),
		Organization: join(", ", append([]string{v.Org.Name}, v.Org.Units...)...),
		Title:        strings.TrimSpace(v.Title),
		Role:         strings.TrimSpace(v.Role),
		TimeZone:     strings.TrimSpace(v.TZ),
		Description:  strings.TrimSpace(v.Desc),
	}
	if c.FullName == "" {
		c.FullName = join(" ", v.N.Prefix, v.N.Given, v.N.Middle, v.N.Family, v.N.Suffix)
	}
	for _, a := range v.Adr {
		if c.Address = join(", ", a.Locality, a.Region, a.Country); c.Address != "" {
			break
		}
	}
	return c
}

// FetchVCard asks for peer's vCard (XEP-0054 §3.3); peer's server answers
// for them. Someone without one has an empty VCard: servers say so with
// service-unavailable or item-not-found (§3.3), or an empty <vCard/>.
func (c *Client) FetchVCard(ctx context.Context, peer jid.JID) (VCard, error) {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	var reply vcardXML
	query := xmlstream.Wrap(nil, xml.StartElement{Name: xml.Name{Space: vcardNS, Local: "vCard"}})
	err := c.session.UnmarshalIQElement(ctx, query, stanza.IQ{Type: stanza.GetIQ, To: peer.Bare()}, &reply)
	var se stanza.Error
	if errors.As(err, &se) && (se.Condition == stanza.ServiceUnavailable || se.Condition == stanza.ItemNotFound) {
		return VCard{}, nil
	}
	if err != nil {
		return VCard{}, fmt.Errorf("fetching %s's vCard: %w", peer.Bare(), err)
	}
	return reply.card(), nil
}
