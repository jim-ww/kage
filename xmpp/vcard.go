package xmpp

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"mellium.im/xmlstream"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/stanza"
)

const (
	vcardNS       = "vcard-temp"
	vcardUpdateNS = "vcard-temp:x:update"
)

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

// vcardNode is one element of a vCard, kept as it came: a vCard is replaced
// whole (§3.2), so what kage doesn't edit (a PHOTO, an address, an
// email's type) has to be sent back as it was.
type vcardNode struct {
	XMLName xml.Name
	Attrs   []xml.Attr `xml:",any,attr"`
	Inner   []byte     `xml:",innerxml"`
}

// write writes n back out in the namespace it's in, its parent's: its
// attributes but for namespaced ones, which it can't declare (xml:lang
// needs none).
func (n vcardNode) write(b *bytes.Buffer) {
	b.WriteString("<" + n.XMLName.Local)
	for _, a := range n.Attrs {
		name := a.Name.Local
		switch a.Name.Space {
		case "":
			if name == "xmlns" {
				continue
			}
		case "http://www.w3.org/XML/1998/namespace":
			name = "xml:" + name
		default:
			continue
		}
		b.WriteString(" " + name + `="`)
		_ = xml.EscapeText(b, []byte(a.Value))
		b.WriteString(`"`)
	}
	b.WriteString(">")
	b.Write(n.Inner)
	b.WriteString("</" + n.XMLName.Local + ">")
}

type vcardNodes struct {
	XMLName  xml.Name    `xml:"vcard-temp vCard"`
	Children []vcardNode `xml:",any"`
}

// UnmarshalXML implements xml.Unmarshaler. A token stream, as an IQ's
// payload is, fills no ",innerxml" field: the vCard is written out and
// decoded from its bytes.
func (v *vcardNodes) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	var b bytes.Buffer
	e := xml.NewEncoder(&b)
	tok := xml.Token(start)
	for depth := 0; ; {
		switch t := tok.(type) {
		case xml.StartElement:
			// The encoder declares each element's namespace itself, and
			// vcard-temp's inside the vCard is its default.
			t.Attr = slices.DeleteFunc(slices.Clone(t.Attr), func(a xml.Attr) bool {
				return a.Name.Space == "xmlns" || (a.Name.Space == "" && a.Name.Local == "xmlns")
			})
			if depth > 0 && t.Name.Space == vcardNS {
				t.Name.Space = ""
			}
			tok = t
			depth++
		case xml.EndElement:
			if depth > 1 && t.Name.Space == vcardNS {
				t.Name.Space = ""
			}
			tok = t
			depth--
		}
		if err := e.EncodeToken(tok); err != nil {
			return err
		}
		if depth == 0 {
			break
		}
		var err error
		if tok, err = d.Token(); err != nil {
			return err
		}
	}
	if err := e.Flush(); err != nil {
		return err
	}
	type plain vcardNodes
	return xml.Unmarshal(b.Bytes(), (*plain)(v))
}

// vcardValueIn is, for the elements kage edits, the child that holds an
// element's value: an EMAIL's in USERID, a TEL's in NUMBER (§3.1); "" for
// those holding it as text.
var vcardValueIn = map[string]string{
	"FN": "", "NICKNAME": "", "BDAY": "", "URL": "", "TITLE": "", "ROLE": "", "TZ": "", "DESC": "",
	"EMAIL": "USERID", "TEL": "NUMBER",
}

// UpdateVCard changes the account's own vCard (§3.2): each of changes, by
// element name (FN, NICKNAME, EMAIL, ...), sets the first such element's
// value, adds one when there's none, or removes it when set to "". The rest
// of the vCard is sent back as the server has it.
func (c *Client) UpdateVCard(ctx context.Context, changes map[string]string) error {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	var current vcardNodes
	query := xmlstream.Wrap(nil, xml.StartElement{Name: xml.Name{Space: vcardNS, Local: "vCard"}})
	err := c.session.UnmarshalIQElement(ctx, query, stanza.IQ{Type: stanza.GetIQ}, &current)
	var se stanza.Error
	if err != nil && !(errors.As(err, &se) && (se.Condition == stanza.ServiceUnavailable || se.Condition == stanza.ItemNotFound)) {
		return fmt.Errorf("reading our vCard: %w", err)
	}
	updated, err := editVCard(current.Children, changes)
	if err != nil {
		return err
	}
	if err := c.session.UnmarshalIQElement(ctx, xml.NewDecoder(bytes.NewReader(vcardXMLOf(updated))), stanza.IQ{Type: stanza.SetIQ}, nil); err != nil {
		return fmt.Errorf("saving our vCard: %w", err)
	}
	return nil
}

// vcardXMLOf is a vCard of nodes.
func vcardXMLOf(nodes []vcardNode) []byte {
	var b bytes.Buffer
	b.WriteString(`<vCard xmlns="vcard-temp">`)
	for _, n := range nodes {
		n.write(&b)
	}
	b.WriteString("</vCard>")
	return b.Bytes()
}

// editVCard applies changes (see UpdateVCard) to a vCard's elements.
func editVCard(nodes []vcardNode, changes map[string]string) ([]vcardNode, error) {
	out := make([]vcardNode, 0, len(nodes)+len(changes))
	done := map[string]bool{}
	for _, n := range nodes {
		name := n.XMLName.Local
		value, change := changes[name]
		if !change || done[name] {
			out = append(out, n)
			continue
		}
		done[name] = true
		if value == "" {
			continue
		}
		edited, err := setVCardValue(n, vcardValueIn[name], value)
		if err != nil {
			return nil, fmt.Errorf("editing our vCard's %s: %w", name, err)
		}
		out = append(out, edited)
	}
	for _, name := range slices.Sorted(maps.Keys(changes)) {
		value := changes[name]
		in, known := vcardValueIn[name]
		if !known {
			return nil, fmt.Errorf("vCard element %s isn't one kage edits", name)
		}
		if done[name] || value == "" {
			continue
		}
		n, err := setVCardValue(vcardNode{XMLName: xml.Name{Local: name}}, in, value)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}

// setVCardValue is n holding value: as its text, or in its child named in,
// the rest of its children kept.
func setVCardValue(n vcardNode, in, value string) (vcardNode, error) {
	var text bytes.Buffer
	if err := xml.EscapeText(&text, []byte(value)); err != nil {
		return n, err
	}
	if in == "" {
		n.Inner = text.Bytes()
		return n, nil
	}
	var children vcardNodes
	if err := xml.Unmarshal(append(append([]byte("<vCard xmlns='vcard-temp'>"), n.Inner...), "</vCard>"...), &children); err != nil {
		return n, err
	}
	var inner bytes.Buffer
	set := false
	for _, ch := range children.Children {
		if ch.XMLName.Local == in && !set {
			ch.Inner, set = text.Bytes(), true
		}
		ch.write(&inner)
	}
	if !set {
		inner.WriteString("<" + in + ">" + text.String() + "</" + in + ">")
	}
	n.Inner = inner.Bytes()
	return n, nil
}

// FetchVCardPhoto is peer's vCard photo (XEP-0153 §3.1), nil if it has
// none. The image's own bytes say what type it is, whatever its TYPE says
// (§5): a PNG, JPEG or GIF, else it's none kage shows.
func (c *Client) FetchVCardPhoto(ctx context.Context, peer jid.JID) (data []byte, mediaType string, err error) {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	var reply struct {
		BinVal string `xml:"PHOTO>BINVAL"`
	}
	query := xmlstream.Wrap(nil, xml.StartElement{Name: xml.Name{Space: vcardNS, Local: "vCard"}})
	err = c.session.UnmarshalIQElement(ctx, query, stanza.IQ{Type: stanza.GetIQ, To: peer.Bare()}, &reply)
	var se stanza.Error
	if errors.As(err, &se) && (se.Condition == stanza.ServiceUnavailable || se.Condition == stanza.ItemNotFound) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("fetching %s's vCard: %w", peer.Bare(), err)
	}
	return decodeVCardPhoto(reply.BinVal, peer.Bare().String())
}

// decodeVCardPhoto is a PHOTO's BINVAL decoded, whitespace ignored (§5).
func decodeVCardPhoto(binval, from string) ([]byte, string, error) {
	encoded := strings.Join(strings.Fields(binval), "")
	if encoded == "" {
		return nil, "", nil
	}
	if n := base64.StdEncoding.DecodedLen(len(encoded)); n > AvatarMaxBytes {
		return nil, "", fmt.Errorf("vCard photo from %s is %d bytes, over the %d limit", from, n, AvatarMaxBytes)
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, "", fmt.Errorf("decoding %s's vCard photo: %w", from, err)
	}
	mediaType := http.DetectContentType(data)
	switch mediaType {
	case "image/png", "image/jpeg", "image/gif":
		return data, mediaType, nil
	}
	return nil, "", fmt.Errorf("%s's vCard photo is %s, not an image kage shows", from, mediaType)
}

// photoUpdate is the <x/> our presence carries with our vCard photo's hash
// (XEP-0153 §4.1): empty until we know it, an empty <photo/> for none.
func (c *Client) photoUpdate() xml.TokenReader {
	c.mu.Lock()
	hash := c.ownPhoto
	c.mu.Unlock()
	var photo xml.TokenReader
	if hash != nil {
		photo = xmlstream.Wrap(xmlstream.Token(xml.CharData(*hash)), xml.StartElement{Name: xml.Name{Local: "photo"}})
	}
	return xmlstream.Wrap(photo, xml.StartElement{Name: xml.Name{Space: vcardUpdateNS, Local: "x"}})
}

// OwnPhotoHash is our vCard photo's hash as our presence gives it, and
// whether it's known yet.
func (c *Client) OwnPhotoHash() (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ownPhoto == nil {
		return "", false
	}
	return *c.ownPhoto, true
}

// RefreshOwnPhoto fetches our own vCard for the hash of its photo, which
// presence sent from then on carries (XEP-0153 §4.1), and reports whether
// it changed: if so, presence already sent needs sending again.
func (c *Client) RefreshOwnPhoto(ctx context.Context) (changed bool, err error) {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	var reply struct {
		BinVal string `xml:"PHOTO>BINVAL"`
	}
	query := xmlstream.Wrap(nil, xml.StartElement{Name: xml.Name{Space: vcardNS, Local: "vCard"}})
	err = c.session.UnmarshalIQElement(ctx, query, stanza.IQ{Type: stanza.GetIQ}, &reply)
	var se stanza.Error
	if errors.As(err, &se) && (se.Condition == stanza.ServiceUnavailable || se.Condition == stanza.ItemNotFound) {
		err = nil
	}
	if err != nil {
		return false, fmt.Errorf("fetching our vCard: %w", err)
	}
	hash, err := photoHash(reply.BinVal)
	if err != nil {
		return false, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	changed = c.ownPhoto == nil || *c.ownPhoto != hash
	c.ownPhoto = &hash
	return changed, nil
}

// photoHash is the hex SHA-1 of a PHOTO's BINVAL decoded, "" for none
// (XEP-0153 §4.1).
func photoHash(binval string) (string, error) {
	encoded := strings.Join(strings.Fields(binval), "")
	if encoded == "" {
		return "", nil
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("decoding our vCard photo: %w", err)
	}
	sum := sha1.Sum(data)
	return hex.EncodeToString(sum[:]), nil
}
