//go:build integration

package xmpp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"slices"
	"testing"

	"mellium.im/xmpp/jid"
)

// TestVCardLive saves our vCard and reads it back, as ourselves and as
// someone else, and checks someone without one reads as empty (XEP-0054).
func TestVCardLive(t *testing.T) {
	ctx := context.Background()
	tlsConfig := devtestTLSConfig(t)
	var b [8]byte
	_, _ = rand.Read(b[:])
	addr := "kagetest-" + hex.EncodeToString(b[:]) + "@localhost"
	if err := Register(ctx, addr, "pw", tlsConfig); err != nil {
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

	other, err := Dial(ctx, "alice@localhost", "alicepw", tlsConfig)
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
}
