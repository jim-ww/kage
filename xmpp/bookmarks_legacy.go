package xmpp

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"mellium.im/xmlstream"
	"mellium.im/xmpp/bookmarks"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/pubsub"
	"mellium.im/xmpp/stanza"
)

// Legacy bookmarks (XEP-0048) live in private XML storage (XEP-0049),
// read and written whole.
const (
	privateNS         = "jabber:iq:private"
	legacyBookmarksNS = "storage:bookmarks"
)

// legacyElem is an element of the legacy storage, kept as it came so
// writing the storage back loses nothing another client put there.
type legacyElem struct {
	XMLName  xml.Name
	Attrs    []xml.Attr   `xml:",any,attr"`
	Text     string       `xml:",chardata"`
	Children []legacyElem `xml:",any"`
}

// MarshalXML writes e as it came, but for its namespace declarations: the
// encoder makes its own, and a second xmlns would make it not XML.
func (e legacyElem) MarshalXML(enc *xml.Encoder, _ xml.StartElement) error {
	type plain legacyElem
	p := plain(e)
	p.Attrs = slices.DeleteFunc(slices.Clone(e.Attrs), func(a xml.Attr) bool {
		return a.Name.Space == "xmlns" || (a.Name.Space == "" && a.Name.Local == "xmlns")
	})
	return enc.Encode(p)
}

// child is the text of e's child named name.
func (e legacyElem) child(name string) string {
	for _, c := range e.Children {
		if c.XMLName.Local == name {
			return c.Text
		}
	}
	return ""
}

func (e legacyElem) attr(name string) string {
	for _, a := range e.Attrs {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

type legacyStorage struct {
	XMLName  xml.Name     `xml:"storage:bookmarks storage"`
	Elements []legacyElem `xml:",any"`
}

// conferenceRoom is the bare room JID of a conference element, "" for any
// other element or a bad JID.
func (e legacyElem) conferenceRoom() string {
	if e.XMLName.Local != "conference" {
		return ""
	}
	j, err := jid.Parse(e.attr("jid"))
	if err != nil {
		return ""
	}
	return j.Bare().String()
}

func (c *Client) legacyStorage(ctx context.Context) (legacyStorage, error) {
	query := xmlstream.Wrap(
		xmlstream.Wrap(nil, xml.StartElement{Name: xml.Name{Space: legacyBookmarksNS, Local: "storage"}}),
		xml.StartElement{Name: xml.Name{Space: privateNS, Local: "query"}},
	)
	var resp struct {
		Storage legacyStorage `xml:"storage:bookmarks storage"`
	}
	err := c.session.UnmarshalIQElement(ctx, query, stanza.IQ{Type: stanza.GetIQ}, &resp)
	return resp.Storage, err
}

// LegacyBookmarks fetches the rooms in our legacy bookmarks, from private
// storage and from PEP (see pepLegacyStorage), each room once. A server
// without either has none, not an error.
func (c *Client) LegacyBookmarks(ctx context.Context) ([]Bookmark, error) {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	storage, err := c.legacyStorage(ctx)
	if err != nil {
		var se stanza.Error
		if !errors.As(err, &se) || (se.Condition != stanza.ItemNotFound && se.Condition != stanza.ServiceUnavailable && se.Condition != stanza.FeatureNotImplemented) {
			return nil, fmt.Errorf("fetching legacy bookmarks: %w", err)
		}
	}
	out := legacyBookmarks(storage)
	pep, err := c.pepLegacyStorage(ctx)
	if err != nil {
		return nil, err
	}
	for _, b := range legacyBookmarks(pep) {
		if !slices.ContainsFunc(out, func(have Bookmark) bool { return have.Room == b.Room }) {
			out = append(out, b)
		}
	}
	return out, nil
}

// compatPEPFeature is the server keeping our bookmarks (XEP-0402) and
// legacy ones in PEP the same (XEP-0402 §5.3).
const compatPEPFeature = bookmarks.NS + "#compat-pep"

// pepLegacyNode is where the current version of legacy bookmarks keeps
// them (XEP-0048 §3), the one item "current" of a private PEP node.
const (
	pepLegacyNode   = legacyBookmarksNS
	pepLegacyItemID = "current"
)

// pepLegacyStorage is our legacy bookmarks in PEP. An account without
// PEP, or without the node, has none.
func (c *Client) pepLegacyStorage(ctx context.Context) (legacyStorage, error) {
	if err := c.requirePEP(ctx); errors.Is(err, ErrNoPEP) {
		return legacyStorage{}, nil
	} else if err != nil {
		return legacyStorage{}, err
	}
	query := xmlstream.Wrap(
		xmlstream.Wrap(nil, xml.StartElement{Name: xml.Name{Local: "items"}, Attr: []xml.Attr{{Name: xml.Name{Local: "node"}, Value: pepLegacyNode}}}),
		xml.StartElement{Name: xml.Name{Space: pubsub.NS, Local: "pubsub"}},
	)
	var resp struct {
		Items []struct {
			ID      string        `xml:"id,attr"`
			Storage legacyStorage `xml:"storage:bookmarks storage"`
		} `xml:"items>item"`
	}
	if err := c.session.UnmarshalIQElement(ctx, query, stanza.IQ{Type: stanza.GetIQ}, &resp); err != nil {
		var se stanza.Error
		if errors.As(err, &se) && (se.Condition == stanza.ItemNotFound || se.Condition == stanza.FeatureNotImplemented || se.Condition == stanza.ServiceUnavailable) {
			return legacyStorage{}, nil
		}
		return legacyStorage{}, fmt.Errorf("fetching legacy bookmarks from PEP: %w", err)
	}
	for _, it := range resp.Items {
		if it.ID == pepLegacyItemID {
			return it.Storage, nil
		}
	}
	if len(resp.Items) > 0 {
		return resp.Items[len(resp.Items)-1].Storage, nil
	}
	return legacyStorage{}, nil
}

func legacyBookmarks(storage legacyStorage) []Bookmark {
	var out []Bookmark
	for _, e := range storage.Elements {
		room := e.conferenceRoom()
		if room == "" {
			continue
		}
		autojoin := strings.TrimSpace(e.attr("autojoin"))
		out = append(out, Bookmark{
			Room:     room,
			Name:     e.attr("name"),
			Nick:     strings.TrimSpace(e.child("nick")),
			Password: e.child("password"),
			Autojoin: autojoin == "true" || autojoin == "1",
		})
	}
	return out
}

// RemoveLegacyBookmark drops room from our legacy bookmarks, in private
// storage and in PEP, leaving the rest as they were. Nothing is written
// where it isn't, nor in PEP when the server keeps that the same as our
// bookmarks (see RemoveBookmark).
func (c *Client) RemoveLegacyBookmark(ctx context.Context, room string) error {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	storage, err := c.legacyStorage(ctx)
	var se stanza.Error
	switch {
	case err == nil:
		if dropLegacyBookmark(&storage, room) {
			if err := c.writeLegacyStorage(ctx, storage); err != nil {
				return err
			}
		}
	case !errors.As(err, &se):
		return fmt.Errorf("fetching legacy bookmarks: %w", err)
	}
	if err := c.requirePrivatePEP(ctx); err != nil {
		return nil
	}
	if account, err := c.ownInfo(ctx); err != nil || account.features[compatPEPFeature] {
		return nil
	}
	pep, err := c.pepLegacyStorage(ctx)
	if err != nil {
		return err
	}
	if !dropLegacyBookmark(&pep, room) {
		return nil
	}
	raw, err := xml.Marshal(pep)
	if err != nil {
		return err
	}
	return c.publishWithOptions(ctx, pepLegacyNode, pepLegacyItemID, func() xml.TokenReader {
		return xml.NewDecoder(bytes.NewReader(raw))
	}, bookmarkNodeOptions...)
}

// dropLegacyBookmark removes room from storage, reporting whether it was
// there.
func dropLegacyBookmark(storage *legacyStorage, room string) bool {
	n := len(storage.Elements)
	storage.Elements = slices.DeleteFunc(storage.Elements, func(e legacyElem) bool { return e.conferenceRoom() == room })
	return len(storage.Elements) != n
}

func (c *Client) writeLegacyStorage(ctx context.Context, storage legacyStorage) error {
	raw, err := xml.Marshal(storage)
	if err != nil {
		return err
	}
	query := xmlstream.Wrap(xml.NewDecoder(bytes.NewReader(raw)), xml.StartElement{Name: xml.Name{Space: privateNS, Local: "query"}})
	return c.session.UnmarshalIQElement(ctx, query, stanza.IQ{Type: stanza.SetIQ}, nil)
}

// publishLegacyBookmark adds or updates b in our legacy bookmarks,
// keeping what other clients put in its element and the rest as they
// were. Nothing is written when it's already there as it is.
func (c *Client) publishLegacyBookmark(ctx context.Context, b Bookmark) error {
	storage, err := c.legacyStorage(ctx)
	if err != nil {
		var se stanza.Error
		if !errors.As(err, &se) || se.Condition != stanza.ItemNotFound {
			return fmt.Errorf("fetching legacy bookmarks: %w", err)
		}
	}
	if !putLegacyBookmark(&storage, b) {
		return nil
	}
	return c.writeLegacyStorage(ctx, storage)
}

// putLegacyBookmark sets b in storage, reporting whether it changed.
func putLegacyBookmark(storage *legacyStorage, b Bookmark) bool {
	i := slices.IndexFunc(storage.Elements, func(e legacyElem) bool { return e.conferenceRoom() == b.Room })
	if i >= 0 && slices.Equal(legacyBookmarks(legacyStorage{Elements: storage.Elements[i : i+1]}), []Bookmark{b}) {
		return false
	}
	var e legacyElem
	if i >= 0 {
		e = storage.Elements[i]
	} else {
		e = legacyElem{XMLName: xml.Name{Space: legacyBookmarksNS, Local: "conference"}, Attrs: []xml.Attr{{Name: xml.Name{Local: "jid"}, Value: b.Room}}}
	}
	e.setAttr("name", b.Name)
	e.setAttr("autojoin", strconv.FormatBool(b.Autojoin))
	e.setChild("nick", b.Nick)
	e.setChild("password", b.Password)
	if i >= 0 {
		storage.Elements[i] = e
	} else {
		storage.Elements = append(storage.Elements, e)
	}
	return true
}

// setAttr sets e's attribute name to value, dropping it for "".
func (e *legacyElem) setAttr(name, value string) {
	e.Attrs = slices.DeleteFunc(slices.Clone(e.Attrs), func(a xml.Attr) bool { return a.Name.Space == "" && a.Name.Local == name })
	if value != "" {
		e.Attrs = append(e.Attrs, xml.Attr{Name: xml.Name{Local: name}, Value: value})
	}
}

// setChild sets the text of e's child name to value, dropping it for "".
func (e *legacyElem) setChild(name, value string) {
	e.Children = slices.DeleteFunc(slices.Clone(e.Children), func(c legacyElem) bool { return c.XMLName.Local == name })
	if value != "" {
		e.Children = append(e.Children, legacyElem{XMLName: xml.Name{Space: legacyBookmarksNS, Local: name}, Text: value})
	}
}
