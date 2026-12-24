package xmpp

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"mellium.im/xmlstream"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/pubsub"
	"mellium.im/xmpp/stanza"
)

// XEP-0084 (User Avatar): a contact publishes their avatar as two PEP
// nodes — metadata, listing what's available and the SHA-1 of each, and
// data, holding the base64 bytes under an item id equal to that same SHA-1.
// The id being the content hash is what makes caching trivial: hash what we
// already have, and if it matches the advertised id there is nothing to
// fetch.
const (
	avatarMetadataNode = "urn:xmpp:avatar:metadata"
	avatarDataNode     = "urn:xmpp:avatar:data"
	// The namespaces are spelled the same as the node names, but are a
	// separate thing — the node is where an item lives, the namespace is
	// what the item's payload is.
	avatarMetadataNS = "urn:xmpp:avatar:metadata"
	avatarDataNS     = "urn:xmpp:avatar:data"
	// avatarEmptyItemID is the item id the "no avatar" metadata is
	// published under. Any id would do; a fixed one keeps a contact's
	// removal from accumulating items.
	avatarEmptyItemID = "current"
)

// avatarNodeOptions are what both avatar nodes are published with.
var avatarNodeOptions = []nodeOption{{"pubsub#access_model", "open"}}

// AvatarMaxBytes caps how large an avatar we're willing to pull down. A
// contact controls this number entirely, and the whole thing is base64 in a
// single stanza, so it needs a bound that isn't "whatever they sent".
const AvatarMaxBytes = 1 << 20

// AvatarInfo describes one published avatar: its SHA-1 (which is also the
// data node's item id), its media type, and its size. URL is where one
// hosted over HTTP rather than in the data node is (XEP-0084 §4.2.1).
type AvatarInfo struct {
	ID    string
	Type  string
	Bytes int
	URL   string
}

// metadataElem is the payload of the avatar metadata node. A contact may
// advertise several renditions; those with a url attribute live over HTTP
// rather than in the data node.
type metadataElem struct {
	Info []struct {
		ID     string `xml:"id,attr"`
		Type   string `xml:"type,attr"`
		Bytes  int    `xml:"bytes,attr"`
		URL    string `xml:"url,attr"`
		Width  int    `xml:"width,attr"`
		Height int    `xml:"height,attr"`
	} `xml:"urn:xmpp:avatar:metadata info"`
}

// avatarDataItems is a data node's items as fetched.
type avatarDataItems struct {
	Items []struct {
		ID   string `xml:"id,attr"`
		Data string `xml:"urn:xmpp:avatar:data data"`
	} `xml:"items>item"`
}

// item is the data of the item id, which a server that doesn't select the
// item asked for may have sent among others.
func (r avatarDataItems) item(id string) (string, bool) {
	for _, it := range r.Items {
		if it.ID == id {
			return it.Data, true
		}
	}
	return "", false
}

// FetchAvatarMetadata reports the renditions of the avatar peerJID
// currently publishes in PEP (XEP-0084 §4.2: a PNG, and maybe other
// formats). None, without an error, when they publish none: no node at
// all, or a metadata item with no <info/>, which is how XEP-0084 says "I
// removed my avatar".
func (c *Client) FetchAvatarMetadata(ctx context.Context, peerJID string) ([]AvatarInfo, error) {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	peer, err := jid.Parse(peerJID)
	if err != nil {
		return nil, fmt.Errorf("parsing peer jid %q: %w", peerJID, err)
	}

	iter := pubsub.FetchIQ(ctx, stanza.IQ{To: peer}, c.session, pubsub.Query{Node: avatarMetadataNode})
	defer iter.Close()

	if !iter.Next() {
		if err := iter.Err(); err != nil {
			// No metadata node at all is just "no avatar" - never
			// published, or deleted - and reported as such, so a cached
			// copy of one they took down gets dropped. Anything else (not
			// subscribed, a timeout) says nothing about whether they have
			// one.
			if errors.Is(err, stanza.Error{Condition: stanza.ItemNotFound}) {
				return nil, nil
			}
			return nil, fmt.Errorf("fetching avatar metadata for %s: %w", peerJID, err)
		}
		return nil, nil
	}
	_, r := iter.Item()
	var meta metadataElem
	if err := xml.NewTokenDecoder(r).Decode(&meta); err != nil {
		return nil, fmt.Errorf("decoding avatar metadata from %s: %w", peerJID, err)
	}
	var infos []AvatarInfo
	for _, in := range meta.Info {
		if in.ID == "" {
			continue
		}
		infos = append(infos, AvatarInfo{ID: in.ID, Type: in.Type, Bytes: in.Bytes, URL: in.URL})
	}
	return infos, nil
}

// FetchAvatarData pulls the image bytes peerJID published under id — the
// SHA-1 that FetchAvatarMetadata reported. The returned bytes are not
// verified against that hash; callers that care (see the daemon's avatar
// cache) check it themselves, since it's also what they key the cache on.
func (c *Client) FetchAvatarData(ctx context.Context, peerJID, id string) ([]byte, error) {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	peer, err := jid.Parse(peerJID)
	if err != nil {
		return nil, fmt.Errorf("parsing peer jid %q: %w", peerJID, err)
	}

	// pubsub.Query.Item puts the id on <items/>, not on an <item/> in it.
	query := xmlstream.Wrap(
		xmlstream.Wrap(
			xmlstream.Wrap(nil, xml.StartElement{Name: xml.Name{Local: "item"}, Attr: []xml.Attr{{Name: xml.Name{Local: "id"}, Value: id}}}),
			xml.StartElement{Name: xml.Name{Local: "items"}, Attr: []xml.Attr{{Name: xml.Name{Local: "node"}, Value: avatarDataNode}}},
		),
		xml.StartElement{Name: xml.Name{Space: pubsub.NS, Local: "pubsub"}},
	)
	var resp avatarDataItems
	if err := c.session.UnmarshalIQElement(ctx, query, stanza.IQ{Type: stanza.GetIQ, To: peer}, &resp); err != nil {
		return nil, fmt.Errorf("fetching avatar data %s from %s: %w", id, peerJID, err)
	}
	payload, ok := resp.item(id)
	if !ok {
		return nil, fmt.Errorf("no avatar data %s published by %s", id, peerJID)
	}
	// Servers and clients wrap base64 at various widths; the decoder wants
	// it unbroken.
	encoded := strings.Join(strings.Fields(payload), "")
	if decodedLen := base64.StdEncoding.DecodedLen(len(encoded)); decodedLen > AvatarMaxBytes {
		return nil, fmt.Errorf("avatar from %s is %d bytes, over the %d limit", peerJID, decodedLen, AvatarMaxBytes)
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("decoding base64 avatar data from %s: %w", peerJID, err)
	}
	if len(data) > AvatarMaxBytes {
		return nil, fmt.Errorf("avatar from %s is %d bytes, over the %d limit", peerJID, len(data), AvatarMaxBytes)
	}
	return data, nil
}

// avatarPublishOverhead is what publishing an avatar's data adds around its
// base64: the IQ, pubsub publish and item, and the publish-options form.
const avatarPublishOverhead = 1024

// AvatarFitBytes is the largest avatar whose publish stanza fits in what
// the server says it accepts (XEP-0478), 0 if it didn't say.
func (c *Client) AvatarFitBytes() int {
	max := c.MaxStanzaBytes()
	if max == 0 {
		return 0
	}
	return base64.StdEncoding.DecodedLen(max - avatarPublishOverhead)
}

// AvatarImage is one rendition of an avatar to publish.
type AvatarImage struct {
	Data          []byte
	Type          string
	Width, Height int
}

// PublishAvatar publishes img, a PNG (XEP-0084 §4.2.1 has every avatar
// published as PNG at least), as this account's avatar, with alternates in
// other formats beside it (an animated GIF, say) for contacts whose clients
// pick those. Each rendition goes to the data node under an item id equal
// to its SHA-1, and the metadata node lists them all under the PNG's id,
// so a contact can tell from metadata alone whether what they already
// cached is current. It returns the PNG's id.
//
// Both nodes are published to with open access (publish-options): an
// avatar nobody can fetch is pointless, and PEP's default access model is
// not "anyone".
func (c *Client) PublishAvatar(ctx context.Context, img AvatarImage, alternates ...AvatarImage) (string, error) {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	all := append([]AvatarImage{img}, alternates...)
	for _, r := range all {
		if len(r.Data) == 0 {
			return "", fmt.Errorf("avatar is empty")
		}
		if len(r.Data) > AvatarMaxBytes {
			return "", fmt.Errorf("avatar is %d bytes, over the %d limit", len(r.Data), AvatarMaxBytes)
		}
		if fit := c.AvatarFitBytes(); fit > 0 && len(r.Data) > fit {
			return "", fmt.Errorf("avatar is %d bytes, over the %d that fit in a stanza the server accepts", len(r.Data), fit)
		}
	}
	if err := c.requirePEP(ctx); err != nil {
		return "", err
	}

	// The data node holds every rendition, where PEP's default keeps one.
	dataOptions := append(slices.Clone(avatarNodeOptions), nodeOption{"pubsub#max_items", strconv.Itoa(len(all))})
	var infos [][]xml.Attr
	for _, r := range all {
		id := avatarID(r.Data)
		dataElem := func() xml.TokenReader {
			return xmlstream.Wrap(
				xmlstream.Token(xml.CharData(base64.StdEncoding.EncodeToString(r.Data))),
				xml.StartElement{Name: xml.Name{Space: avatarDataNS, Local: "data"}},
			)
		}
		if err := c.publishWithOptions(ctx, avatarDataNode, id, dataElem, dataOptions...); err != nil {
			return "", fmt.Errorf("publishing avatar data: %w", err)
		}
		attrs := []xml.Attr{
			{Name: xml.Name{Local: "id"}, Value: id},
			{Name: xml.Name{Local: "bytes"}, Value: strconv.Itoa(len(r.Data))},
			{Name: xml.Name{Local: "type"}, Value: r.Type},
		}
		if r.Width > 0 && r.Height > 0 {
			attrs = append(attrs,
				xml.Attr{Name: xml.Name{Local: "width"}, Value: strconv.Itoa(r.Width)},
				xml.Attr{Name: xml.Name{Local: "height"}, Value: strconv.Itoa(r.Height)},
			)
		}
		infos = append(infos, attrs)
	}

	id := avatarID(img.Data)
	metaElem := func() xml.TokenReader {
		var elems []xml.TokenReader
		for _, attrs := range infos {
			elems = append(elems, xmlstream.Wrap(nil, xml.StartElement{
				Name: xml.Name{Space: avatarMetadataNS, Local: "info"},
				Attr: attrs,
			}))
		}
		return xmlstream.Wrap(
			xmlstream.MultiReader(elems...),
			xml.StartElement{Name: xml.Name{Space: avatarMetadataNS, Local: "metadata"}},
		)
	}
	// The metadata item carries the PNG's id (XEP-0084 §4.2): contacts
	// compare that id against what they cached, and an "id" that varied
	// per publish would make every contact re-download.
	if err := c.publishWithOptions(ctx, avatarMetadataNode, id, metaElem, avatarNodeOptions...); err != nil {
		return "", fmt.Errorf("publishing avatar metadata: %w", err)
	}
	return id, nil
}

// avatarID is the item id an avatar is published under: the SHA-1 of its
// bytes, per XEP-0084. Contacts decide whether to re-download by comparing
// this against what they cached, so it must be derived from the content and
// nothing else.
func avatarID(data []byte) string {
	sum := sha1.Sum(data)
	return hex.EncodeToString(sum[:])
}

// DeleteAvatar stops advertising an avatar, by publishing an empty
// <metadata/> — which is how XEP-0084 spells "I have no avatar". The data
// node is left alone deliberately: contacts key their cache on the id the
// metadata advertises, so with nothing advertised the old bytes are
// unreachable, and retracting them is an extra round trip that can fail
// separately and leave the two nodes disagreeing.
func (c *Client) DeleteAvatar(ctx context.Context) error {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	if err := c.requirePEP(ctx); err != nil {
		return err
	}
	empty := func() xml.TokenReader {
		return xmlstream.Wrap(nil, xml.StartElement{Name: xml.Name{Space: avatarMetadataNS, Local: "metadata"}})
	}
	if err := c.publishWithOptions(ctx, avatarMetadataNode, avatarEmptyItemID, empty, avatarNodeOptions...); err != nil {
		return fmt.Errorf("publishing empty avatar metadata: %w", err)
	}
	return nil
}
