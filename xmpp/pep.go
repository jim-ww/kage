package xmpp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"mellium.im/xmlstream"
	"mellium.im/xmpp/form"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/pubsub"
	"mellium.im/xmpp/stanza"
)

// XEP-0373 (OpenPGP Public Keys via PEP): a single metadata node lists which
// key(s) an account has published, and each key gets its own node holding
// the raw (base64-encoded) OpenPGP transferable public key.
const (
	pepOpenPGPNS     = "urn:xmpp:openpgp:0"
	pepMetadataNode  = "urn:xmpp:openpgp:0:public-keys"
	pepKeyNodePrefix = "urn:xmpp:openpgp:0:public-keys:"

	v4FingerprintLen = 40 // in hex
)

// openPGPNodeOptions are the key nodes' configuration: readable by anyone
// (XEP-0373 §4.1, §4.2), notifications without the key (§4.5), the last
// item sent only to a new subscriber (§6.2).
var openPGPNodeOptions = []nodeOption{
	{"pubsub#access_model", "open"},
	{"pubsub#deliver_payloads", "false"},
	{"pubsub#send_last_published_item", "on_sub"},
}

// OpenPGPKeyMetadata is one key an account announces (XEP-0373 §4.2).
type OpenPGPKeyMetadata struct {
	// Fingerprint is its v4 fingerprint, upper case hex.
	Fingerprint string
	// Date is when it was published or updated.
	Date time.Time
}

// PublishOpenPGPKey publishes fingerprint's raw key data (as returned by
// gpg.Export — not armored) to our own PEP nodes: the key itself, then
// the metadata node with its fingerprint added to the keys already
// announced there (XEP-0373 §4.1, §4.2). One published as it is keeps its
// date: a new one has contacts fetch it again.
func (c *Client) PublishOpenPGPKey(ctx context.Context, fingerprint string, keyData []byte) error {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	if err := c.requirePEP(ctx); err != nil {
		return err
	}
	fingerprint = strings.ToUpper(fingerprint)
	own := c.JID.Bare().String()
	announced, err := c.FetchOpenPGPKeyMetadata(ctx, own)
	var se stanza.Error
	if err != nil && !(errors.As(err, &se) && se.Condition == stanza.ItemNotFound) {
		return fmt.Errorf("fetching announced keys: %w", err)
	}
	date := time.Now().UTC()
	if i := slices.IndexFunc(announced, func(k OpenPGPKeyMetadata) bool { return k.Fingerprint == fingerprint }); i >= 0 && !announced[i].Date.IsZero() {
		if published, err := c.FetchOpenPGPKey(ctx, own, fingerprint); err == nil && bytes.Equal(published, keyData) {
			date = announced[i].Date.UTC()
		}
	}
	keyElem := func() xml.TokenReader {
		return xmlstream.Wrap(
			xmlstream.Wrap(
				xmlstream.Token(xml.CharData(base64.StdEncoding.EncodeToString(keyData))),
				xml.StartElement{Name: xml.Name{Space: pepOpenPGPNS, Local: "data"}},
			),
			xml.StartElement{Name: xml.Name{Space: pepOpenPGPNS, Local: "pubkey"}},
		)
	}
	if err := c.publishWithOptions(ctx, pepKeyNodePrefix+fingerprint, date.Format(time.RFC3339), keyElem, openPGPNodeOptions...); err != nil {
		return fmt.Errorf("publishing key node: %w", err)
	}

	keys := []OpenPGPKeyMetadata{{Fingerprint: fingerprint, Date: date}}
	for _, k := range announced {
		if k.Fingerprint != fingerprint {
			keys = append(keys, k)
		}
	}
	if err := c.publishWithOptions(ctx, pepMetadataNode, "current", func() xml.TokenReader { return openPGPMetadataTokens(keys) }, openPGPNodeOptions...); err != nil {
		return fmt.Errorf("publishing metadata node: %w", err)
	}
	return nil
}

// WithdrawOpenPGPKey takes fingerprint off the keys our account announces
// and deletes its key node.
func (c *Client) WithdrawOpenPGPKey(ctx context.Context, fingerprint string) error {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	fingerprint = strings.ToUpper(fingerprint)
	announced, err := c.FetchOpenPGPKeyMetadata(ctx, c.JID.Bare().String())
	if err != nil {
		return fmt.Errorf("fetching announced keys: %w", err)
	}
	keys := slices.DeleteFunc(announced, func(k OpenPGPKeyMetadata) bool { return k.Fingerprint == fingerprint })
	if err := c.publishWithOptions(ctx, pepMetadataNode, "current", func() xml.TokenReader { return openPGPMetadataTokens(keys) }, openPGPNodeOptions...); err != nil {
		return fmt.Errorf("publishing metadata node: %w", err)
	}
	return c.deleteNode(ctx, pepKeyNodePrefix+fingerprint)
}

// openPGPMetadataTokens is a <public-keys-list/> announcing keys.
func openPGPMetadataTokens(keys []OpenPGPKeyMetadata) xml.TokenReader {
	var items []xml.TokenReader
	for _, k := range keys {
		items = append(items, xmlstream.Wrap(nil, xml.StartElement{
			Name: xml.Name{Space: pepOpenPGPNS, Local: "pubkey-metadata"},
			Attr: []xml.Attr{
				{Name: xml.Name{Local: "v4-fingerprint"}, Value: k.Fingerprint},
				{Name: xml.Name{Local: "date"}, Value: k.Date.UTC().Format(time.RFC3339)},
			},
		}))
	}
	return xmlstream.Wrap(xmlstream.MultiReader(items...), xml.StartElement{Name: xml.Name{Space: pepOpenPGPNS, Local: "public-keys-list"}})
}

// makeNodeOpen reconfigures a PEP node's access model to "open" — the whole
// point of publishing an OpenPGP/OMEMO key or bundle here is for anyone
// (mutual contact or not) to discover it, so the access-controlled default
// most PEP node types auto-create with (e.g. "presence", visible only to
// subscribed contacts, or worse "whitelist", visible only to us) defeats the
// purpose. Best-effort: some servers may not honor node reconfiguration, in
// which case the node keeps whatever default access model it was
// auto-created with — logged rather than silently swallowed, since a server
// that rejects this leaves the node invisible to contacts with no other
// symptom on our end (the publish itself still succeeds).
func (c *Client) makeNodeOpen(ctx context.Context, node string) {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	cfg := form.New(
		form.Hidden("FORM_TYPE", form.Value("http://jabber.org/protocol/pubsub#node_config")),
		form.List("pubsub#access_model", form.Value("open")),
	)
	if err := pubsub.SetConfig(ctx, c.session, node, cfg); err != nil {
		slog.Warn("makeNodeOpen: reconfiguring to open access failed", "node", node, "err", err)
		return
	}
	slog.Debug("makeNodeOpen: reconfigured to open access", "node", node)
}

// ErrNoPEP is a publish to our own PEP nodes when the account has none.
var ErrNoPEP = errors.New("the server offers no PEP (XEP-0163) for the account")

// requirePEP fails with ErrNoPEP unless our account has PEP, which every
// publish to our own nodes checks first (XEP-0163 §6.1).
func (c *Client) requirePEP(ctx context.Context) error {
	account, err := c.ownInfo(ctx)
	if err != nil {
		return fmt.Errorf("asking the server whether the account has PEP: %w", err)
	}
	if !account.pep {
		return ErrNoPEP
	}
	return nil
}

// ErrNoPrivatePEP is storing private data in our PEP when the server
// doesn't say it honours publish-options, which would keep it private.
var ErrNoPrivatePEP = errors.New("the server can't keep data in PEP private: it has no publish-options (XEP-0223)")

// publishOptionsFeature is publish-options support (XEP-0060 §7.1.5).
const publishOptionsFeature = "http://jabber.org/protocol/pubsub#publish-options"

// requirePrivatePEP is requirePEP for private data: the account must also
// have publish-options, or the node's access model could be left open
// (XEP-0223 §3).
func (c *Client) requirePrivatePEP(ctx context.Context) error {
	if err := c.requirePEP(ctx); err != nil {
		return err
	}
	account, err := c.ownInfo(ctx)
	if err != nil {
		return err
	}
	if !account.features[publishOptionsFeature] {
		return ErrNoPrivatePEP
	}
	return nil
}

// nodeOption is one node configuration field (XEP-0060 §16.4.4) a node
// is published to with.
type nodeOption struct{ field, value string }

// publishWithOptions publishes the item payload makes as id on our own PEP
// node, with options as publish-options (XEP-0060 §7.1.5): a node that
// doesn't exist yet is created with them. One that exists configured
// otherwise fails the publish (conflict, precondition-not-met); it's then
// reconfigured with them (§8.2) and published to again.
func (c *Client) publishWithOptions(ctx context.Context, node, id string, payload func() xml.TokenReader, options ...nodeOption) error {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	if err := c.requirePEP(ctx); err != nil {
		return err
	}
	publish := func() error {
		fields := []xml.TokenReader{formField("FORM_TYPE", publishOptionsFeature, "hidden")}
		for _, o := range options {
			fields = append(fields, formField(o.field, o.value, ""))
		}
		return c.session.UnmarshalIQElement(ctx, xmlstream.Wrap(
			xmlstream.MultiReader(
				xmlstream.Wrap(
					xmlstream.Wrap(payload(), xml.StartElement{
						Name: xml.Name{Local: "item"},
						Attr: []xml.Attr{{Name: xml.Name{Local: "id"}, Value: id}},
					}),
					xml.StartElement{Name: xml.Name{Local: "publish"}, Attr: []xml.Attr{{Name: xml.Name{Local: "node"}, Value: node}}},
				),
				xmlstream.Wrap(
					xmlstream.Wrap(xmlstream.MultiReader(fields...), xml.StartElement{
						Name: xml.Name{Space: "jabber:x:data", Local: "x"},
						Attr: []xml.Attr{{Name: xml.Name{Local: "type"}, Value: "submit"}},
					}),
					xml.StartElement{Name: xml.Name{Local: "publish-options"}},
				),
			),
			xml.StartElement{Name: xml.Name{Space: pubsub.NS, Local: "pubsub"}},
		), stanza.IQ{Type: stanza.SetIQ}, nil)
	}
	err := publish()
	var se stanza.Error
	if err == nil || !errors.As(err, &se) || se.Condition != stanza.Conflict {
		return err
	}
	fields := []form.Field{form.Hidden("FORM_TYPE", form.Value("http://jabber.org/protocol/pubsub#node_config"))}
	for _, o := range options {
		fields = append(fields, form.Text(o.field, form.Value(o.value)))
	}
	if err := pubsub.SetConfig(ctx, c.session, node, form.New(fields...)); err != nil {
		return fmt.Errorf("reconfiguring %s: %w", node, err)
	}
	return publish()
}

type pubkeyMetadataList struct {
	XMLName xml.Name         `xml:"urn:xmpp:openpgp:0 public-keys-list"`
	Keys    []pubkeyMetadata `xml:"urn:xmpp:openpgp:0 pubkey-metadata"`
}

type pubkeyMetadata struct {
	Fingerprint string `xml:"v4-fingerprint,attr"`
	Date        string `xml:"date,attr"`
}

type pubkeyElem struct {
	XMLName xml.Name `xml:"urn:xmpp:openpgp:0 pubkey"`
	Data    string   `xml:"urn:xmpp:openpgp:0 data"`
}

// FetchOpenPGPKeyMetadata is the keys peerJID announces on their metadata
// node (XEP-0373 §4.3), each fingerprint once.
func (c *Client) FetchOpenPGPKeyMetadata(ctx context.Context, peerJID string) ([]OpenPGPKeyMetadata, error) {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	peer, err := jid.Parse(peerJID)
	if err != nil {
		return nil, fmt.Errorf("parsing peer jid %q: %w", peerJID, err)
	}

	iter := pubsub.FetchIQ(ctx, stanza.IQ{To: peer}, c.session, pubsub.Query{Node: pepMetadataNode, MaxItems: 1})
	defer iter.Close()

	var keys []OpenPGPKeyMetadata
	seen := map[string]bool{}
	for iter.Next() {
		_, r := iter.Item()
		var meta pubkeyMetadataList
		if err := xml.NewTokenDecoder(r).Decode(&meta); err != nil {
			continue
		}
		for _, k := range meta.Keys {
			fpr := strings.ToUpper(k.Fingerprint)
			if len(fpr) < v4FingerprintLen || seen[fpr] {
				continue // a key id at best, which isn't enough to trust a key by
			}
			seen[fpr] = true
			date, _ := time.Parse(time.RFC3339, k.Date)
			keys = append(keys, OpenPGPKeyMetadata{Fingerprint: fpr, Date: date})
		}
	}
	if err := iter.Err(); err != nil {
		return nil, fmt.Errorf("fetching openpgp metadata for %s: %w", peerJID, err)
	}
	return keys, nil
}

// FetchOpenPGPKey fetches the raw (decoded, not armored) OpenPGP public key
// for fingerprint from peerJID's key node: its newest item (XEP-0373 §4.4).
func (c *Client) FetchOpenPGPKey(ctx context.Context, peerJID, fingerprint string) ([]byte, error) {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	peer, err := jid.Parse(peerJID)
	if err != nil {
		return nil, fmt.Errorf("parsing peer jid %q: %w", peerJID, err)
	}

	iter := pubsub.FetchIQ(ctx, stanza.IQ{To: peer}, c.session, pubsub.Query{Node: pepKeyNodePrefix + fingerprint, MaxItems: 1})
	defer iter.Close()

	if !iter.Next() {
		if err := iter.Err(); err != nil {
			return nil, fmt.Errorf("fetching openpgp key %s for %s: %w", fingerprint, peerJID, err)
		}
		return nil, fmt.Errorf("no openpgp key %s published by %s", fingerprint, peerJID)
	}
	_, r := iter.Item()
	var key pubkeyElem
	if err := xml.NewTokenDecoder(r).Decode(&key); err != nil {
		return nil, fmt.Errorf("decoding openpgp key from %s: %w", peerJID, err)
	}
	data, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(key.Data), ""))
	if err != nil {
		return nil, fmt.Errorf("decoding base64 key data from %s: %w", peerJID, err)
	}
	return data, nil
}

// deleteNode deletes one of our own PEP nodes outright (XEP-0060 §8.4),
// rather than just retracting its current item: a node left behind empty
// still answers disco and still shows up as a published-but-contentless
// bundle to peers that enumerate it. Best-effort, like makeNodeOpen - the
// only caller is OMEMO device-ID rotation cleaning up the bundle node of
// the ID it just stopped using, and a leftover node there is untidy rather
// than harmful.
func (c *Client) deleteNode(ctx context.Context, node string) error {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	return c.session.UnmarshalIQElement(ctx, xmlstream.Wrap(
		xmlstream.Wrap(
			nil,
			xml.StartElement{
				Name: xml.Name{Local: "delete"},
				Attr: []xml.Attr{{Name: xml.Name{Local: "node"}, Value: node}},
			},
		),
		xml.StartElement{Name: xml.Name{Space: pubsub.NSOwner, Local: "pubsub"}},
	), stanza.IQ{Type: stanza.SetIQ}, nil)
}
