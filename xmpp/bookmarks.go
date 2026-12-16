package xmpp

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"mellium.im/xmlstream"
	"mellium.im/xmpp/bookmarks"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/pubsub"
	"mellium.im/xmpp/stanza"
)

// Bookmark is a room in our bookmarks (XEP-0402), which every client of the
// account shares.
type Bookmark struct {
	Room     string // bare JID
	Name     string
	Nick     string
	Password string
	Autojoin bool
}

// BookmarksChangedEvent is a PEP push: our bookmarks changed, to re-fetch.
type BookmarksChangedEvent struct{}

func (BookmarksChangedEvent) isEvent() {}

// compatFeature is the server keeping our bookmarks (XEP-0402) and legacy
// ones (XEP-0048) in private XML storage (XEP-0049) the same (§5.3).
const compatFeature = bookmarks.NS + "#compat"

// Bookmarks fetches our bookmarks. A server with no bookmarks node yet has
// none, not an error. Where PEP can't keep them private, they're only in
// private XML storage (see PublishBookmark).
func (c *Client) Bookmarks(ctx context.Context) ([]Bookmark, error) {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	if err := c.requirePrivatePEP(ctx); errors.Is(err, ErrNoPEP) || errors.Is(err, ErrNoPrivatePEP) {
		return c.LegacyBookmarks(ctx)
	}
	iter := bookmarks.Fetch(ctx, c.session)
	defer iter.Close()
	var out []Bookmark
	for iter.Next() {
		b := iter.Bookmark()
		out = append(out, Bookmark{
			Room:     b.JID.Bare().String(),
			Name:     b.Name,
			Nick:     b.Nick,
			Password: b.Password,
			Autojoin: b.Autojoin,
		})
	}
	if err := iter.Err(); err != nil {
		var se stanza.Error
		if errors.As(err, &se) && se.Condition == stanza.ItemNotFound {
			return nil, nil
		}
		return nil, fmt.Errorf("fetching bookmarks: %w", err)
	}
	return out, nil
}

// PublishBookmark adds or updates b, its node private to us (XEP-0402 §3.2),
// keeping the extensions other clients gave it (§3.4). A server that
// doesn't keep private XML storage (XEP-0049) the same gets it there too,
// for clients reading only that, and one whose PEP can't keep it private
// only there (XEP-0479 footnote 54).
func (c *Client) PublishBookmark(ctx context.Context, b Bookmark) error {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	room, err := jid.Parse(b.Room)
	if err != nil {
		return fmt.Errorf("parsing room %q: %w", b.Room, err)
	}
	b.Room = room.Bare().String()
	if err := c.requirePrivatePEP(ctx); errors.Is(err, ErrNoPEP) || errors.Is(err, ErrNoPrivatePEP) {
		return c.publishLegacyBookmark(ctx, b)
	} else if err != nil {
		return err
	}
	item := bookmarks.Channel{JID: room.Bare(), Name: b.Name, Nick: b.Nick, Password: b.Password, Autojoin: b.Autojoin,
		Extensions: c.bookmarkExtensions(ctx, room.Bare())}
	if err := c.publishWithOptions(ctx, bookmarks.NS, b.Room, item.TokenReader, bookmarkNodeOptions...); err != nil {
		return err
	}
	if account, err := c.ownInfo(ctx); err == nil && account.features[compatFeature] {
		return nil
	}
	return c.publishLegacyBookmark(ctx, b)
}

// bookmarkNodeOptions is how the bookmarks node is configured (XEP-0402
// §3.2): kept, every room an item, and visible only to us.
var bookmarkNodeOptions = []nodeOption{
	{"pubsub#persist_items", "true"},
	{"pubsub#max_items", "max"},
	{"pubsub#send_last_published_item", "never"},
	{"pubsub#access_model", "whitelist"},
}

// bookmarkExtensions is what room's bookmark has in <extensions/>, nil
// when there's none or it can't be fetched.
func (c *Client) bookmarkExtensions(ctx context.Context, room jid.JID) []byte {
	// pubsub.Query.Item puts the id on <items/>, not on an <item/> in it.
	query := xmlstream.Wrap(
		xmlstream.Wrap(
			xmlstream.Wrap(nil, xml.StartElement{Name: xml.Name{Local: "item"}, Attr: []xml.Attr{{Name: xml.Name{Local: "id"}, Value: room.String()}}}),
			xml.StartElement{Name: xml.Name{Local: "items"}, Attr: []xml.Attr{{Name: xml.Name{Local: "node"}, Value: bookmarks.NS}}},
		),
		xml.StartElement{Name: xml.Name{Space: pubsub.NS, Local: "pubsub"}},
	)
	var resp struct {
		Items []struct {
			ID         string   `xml:"id,attr"`
			Extensions innerXML `xml:"urn:xmpp:bookmarks:1 conference>extensions"`
		} `xml:"items>item"`
	}
	if err := c.session.UnmarshalIQElement(ctx, query, stanza.IQ{Type: stanza.GetIQ}, &resp); err != nil {
		slog.Debug("reading a bookmark's extensions", "room", room.String(), "err", err)
		return nil
	}
	for _, it := range resp.Items {
		if it.ID == room.String() {
			return it.Extensions
		}
	}
	return nil
}

// innerXML is an element's content re-encoded: xml's ",innerxml" is left
// empty decoding from a token stream, as a session does.
type innerXML []byte

func (x *innerXML) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	var buf bytes.Buffer
	e := xml.NewEncoder(&buf)
	for depth := 0; ; {
		tok, err := d.Token()
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			// The encoder declares the namespace itself.
			t.Attr = slices.DeleteFunc(slices.Clone(t.Attr), func(a xml.Attr) bool {
				return a.Name.Space == "" && a.Name.Local == "xmlns"
			})
			tok = t
		case xml.EndElement:
			if depth == 0 {
				if err := e.Flush(); err != nil {
					return err
				}
				*x = buf.Bytes()
				return nil
			}
			depth--
		}
		if err := e.EncodeToken(tok); err != nil {
			return err
		}
	}
}

// RemoveBookmark retracts room's bookmark. Where PEP can't keep bookmarks
// private there's none to retract: see RemoveLegacyBookmark.
func (c *Client) RemoveBookmark(ctx context.Context, room string) error {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	j, err := jid.Parse(room)
	if err != nil {
		return fmt.Errorf("parsing room %q: %w", room, err)
	}
	if err := c.requirePrivatePEP(ctx); errors.Is(err, ErrNoPEP) || errors.Is(err, ErrNoPrivatePEP) {
		return nil
	}
	return bookmarks.Delete(ctx, c.session, j.Bare())
}

// formField is one data form field (XEP-0004) with a single value.
func formField(name, value, typ string) xml.TokenReader {
	attrs := []xml.Attr{{Name: xml.Name{Local: "var"}, Value: name}}
	if typ != "" {
		attrs = append(attrs, xml.Attr{Name: xml.Name{Local: "type"}, Value: typ})
	}
	return xmlstream.Wrap(
		xmlstream.Wrap(xmlstream.Token(xml.CharData(value)), xml.StartElement{Name: xml.Name{Local: "value"}}),
		xml.StartElement{Name: xml.Name{Local: "field"}, Attr: attrs},
	)
}
