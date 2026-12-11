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

// Bookmarks fetches our bookmarks. A server with no bookmarks node yet has
// none, not an error.
func (c *Client) Bookmarks(ctx context.Context) ([]Bookmark, error) {
	ctx, cancel := c.bound(ctx)
	defer cancel()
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
// keeping the extensions other clients gave it (§3.4).
func (c *Client) PublishBookmark(ctx context.Context, b Bookmark) error {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	room, err := jid.Parse(b.Room)
	if err != nil {
		return fmt.Errorf("parsing room %q: %w", b.Room, err)
	}
	if err := c.requirePEP(ctx); err != nil {
		return err
	}
	item := bookmarks.Channel{JID: room.Bare(), Name: b.Name, Nick: b.Nick, Password: b.Password, Autojoin: b.Autojoin,
		Extensions: c.bookmarkExtensions(ctx, room.Bare())}
	publish := xmlstream.Wrap(
		xmlstream.Wrap(item.TokenReader(), xml.StartElement{
			Name: xml.Name{Local: "item"},
			Attr: []xml.Attr{{Name: xml.Name{Local: "id"}, Value: room.Bare().String()}},
		}),
		xml.StartElement{Name: xml.Name{Local: "publish"}, Attr: []xml.Attr{{Name: xml.Name{Local: "node"}, Value: bookmarks.NS}}},
	)
	options := xmlstream.Wrap(
		xmlstream.Wrap(
			xmlstream.MultiReader(
				formField("FORM_TYPE", "http://jabber.org/protocol/pubsub#publish-options", "hidden"),
				formField("pubsub#persist_items", "true", ""),
				formField("pubsub#max_items", "max", ""),
				formField("pubsub#send_last_published_item", "never", ""),
				formField("pubsub#access_model", "whitelist", ""),
			),
			xml.StartElement{
				Name: xml.Name{Space: "jabber:x:data", Local: "x"},
				Attr: []xml.Attr{{Name: xml.Name{Local: "type"}, Value: "submit"}},
			},
		),
		xml.StartElement{Name: xml.Name{Local: "publish-options"}},
	)
	return c.session.UnmarshalIQElement(ctx, xmlstream.Wrap(
		xmlstream.MultiReader(publish, options),
		xml.StartElement{Name: xml.Name{Space: pubsub.NS, Local: "pubsub"}},
	), stanza.IQ{Type: stanza.SetIQ}, nil)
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

// RemoveBookmark retracts room's bookmark.
func (c *Client) RemoveBookmark(ctx context.Context, room string) error {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	j, err := jid.Parse(room)
	if err != nil {
		return fmt.Errorf("parsing room %q: %w", room, err)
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
