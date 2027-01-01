//go:build integration

package xmpp

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"slices"
	"strings"
	"testing"

	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/stanza"
)

// TestVCardLive saves our vCard and reads it back, as ourselves and as
// someone else, and checks someone without one reads as empty (XEP-0054).
func TestVCardLive(t *testing.T) {
	aliceAcc := newAccount(t)
	ctx := context.Background()
	tlsConfig := devtestTLSConfig(t)
	var b [8]byte
	_, _ = rand.Read(b[:])
	addr := "kagetest-" + hex.EncodeToString(b[:]) + "@localhost"
	if err := Register(ctx, addr, "pw", tlsConfig, nil, nil); err != nil {
		t.Skipf("registering %s: %v", addr, err)
	}
	c, err := Dial(ctx, addr, "pw", tlsConfig)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()
	features, err := c.Features(ctx, "localhost")
	if err != nil {
		t.Fatalf("server features: %v", err)
	}
	if !slices.Contains(features, vcardNS) {
		t.Skip("the server has no vcard-temp")
	}
	me := jid.MustParse(addr)

	if card, err := c.FetchVCard(ctx, me); err != nil || card.FullName != "" {
		t.Fatalf("vCard before saving one = %+v, %v; want empty", card, err)
	}
	if err := c.UpdateVCard(ctx, map[string]string{"FN": "Kage Test", "EMAIL": "kage@example.org"}); err != nil {
		t.Fatalf("saving: %v", err)
	}
	if err := c.UpdateVCard(ctx, map[string]string{"NICKNAME": "kt"}); err != nil {
		t.Fatalf("saving again: %v", err)
	}

	other, err := Dial(ctx, aliceAcc.jid, aliceAcc.pw, tlsConfig)
	if err != nil {
		t.Fatalf("dial alice: %v", err)
	}
	defer other.Close()
	card, err := other.FetchVCard(ctx, me)
	if err != nil {
		t.Fatalf("fetching as alice: %v", err)
	}
	if card.FullName != "Kage Test" || card.Nickname != "kt" || !slices.Equal(card.Emails, []string{"kage@example.org"}) {
		t.Errorf("vCard read back = %+v", card)
	}

	if changed, err := c.RefreshOwnPhoto(ctx); err != nil || !changed {
		t.Fatalf("learning we have no photo: %v, %v", changed, err)
	}
	if hash, known := c.OwnPhotoHash(); !known || hash != "" {
		t.Fatalf("photo hash without a photo = %q, %v", hash, known)
	}

	// A photo, as a client that sets one would; our edits keep it.
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	photo := `<vCard xmlns="vcard-temp"><FN>Kage Test</FN><PHOTO><TYPE>image/png</TYPE><BINVAL>` + base64.StdEncoding.EncodeToString(png) + `</BINVAL></PHOTO></vCard>`
	if err := c.session.UnmarshalIQElement(ctx, xml.NewDecoder(strings.NewReader(photo)), stanza.IQ{Type: stanza.SetIQ}, nil); err != nil {
		t.Fatalf("saving a photo: %v", err)
	}
	if err := c.UpdateVCard(ctx, map[string]string{"NICKNAME": "kt2"}); err != nil {
		t.Fatalf("saving after the photo: %v", err)
	}
	data, mediaType, err := other.FetchVCardPhoto(ctx, me)
	if err != nil || !bytes.Equal(data, png) || mediaType != "image/png" {
		t.Errorf("photo read back = %q, %q, %v", data, mediaType, err)
	}
	if changed, err := c.RefreshOwnPhoto(ctx); err != nil || !changed {
		t.Fatalf("learning our new photo: %v, %v", changed, err)
	}
	sum := sha1.Sum(png)
	if hash, _ := c.OwnPhotoHash(); hash != hex.EncodeToString(sum[:]) {
		t.Errorf("photo hash = %q", hash)
	}
	if changed, err := c.RefreshOwnPhoto(ctx); err != nil || changed {
		t.Errorf("refreshing an unchanged photo: %v, %v", changed, err)
	}
}
