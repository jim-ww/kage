//go:build integration

package xmpp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/xml"
	"maps"
	"slices"
	"strings"
	"testing"

	"mellium.im/xmpp/bookmarks"
	"mellium.im/xmpp/form"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/pubsub"
)

// TestBookmarkExtensionsKeptLive checks updating a bookmark keeps the
// extensions another client gave it (XEP-0402 §3.4).
func TestBookmarkExtensionsKeptLive(t *testing.T) {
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

	const room = "ext@conference.localhost"
	if err := c.PublishBookmark(ctx, Bookmark{Room: room, Autojoin: true}); err != nil {
		t.Fatalf("publishing: %v", err)
	}
	other := `<conference xmlns="urn:xmpp:bookmarks:1" autojoin="true"><extensions><state xmlns="urn:example:client" pinned="1"/></extensions></conference>`
	if _, err := pubsub.Publish(ctx, c.session, bookmarks.NS, room, xml.NewDecoder(strings.NewReader(other))); err != nil {
		t.Fatalf("publishing as another client: %v", err)
	}
	if err := c.PublishBookmark(ctx, Bookmark{Room: room, Nick: "new", Autojoin: true}); err != nil {
		t.Fatalf("updating: %v", err)
	}
	ext := string(c.bookmarkExtensions(ctx, jid.MustParse(room)))
	if !strings.Contains(ext, "urn:example:client") || !strings.Contains(ext, `pinned="1"`) {
		t.Errorf("extensions after update = %q", ext)
	}
	got, err := c.Bookmarks(ctx)
	if err != nil || len(got) != 1 || got[0].Nick != "new" {
		t.Errorf("bookmarks = %+v, %v", got, err)
	}
}

// TestBookmarkNodeReconfiguredLive checks a bookmark is published even when
// another client left the node configured otherwise (XEP-0402 §3.2): the
// node is set back to private and the publish retried.
func TestBookmarkNodeReconfiguredLive(t *testing.T) {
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

	if err := c.PublishBookmark(ctx, Bookmark{Room: "a@conference.localhost", Autojoin: true}); err != nil {
		t.Fatalf("publishing: %v", err)
	}
	open := form.New(
		form.Hidden("FORM_TYPE", form.Value("http://jabber.org/protocol/pubsub#node_config")),
		form.Text("pubsub#access_model", form.Value("presence")),
	)
	if err := pubsub.SetConfig(ctx, c.session, bookmarks.NS, open); err != nil {
		t.Fatalf("reconfiguring as another client: %v", err)
	}
	if err := c.PublishBookmark(ctx, Bookmark{Room: "b@conference.localhost", Autojoin: true}); err != nil {
		t.Fatalf("publishing to the reconfigured node: %v", err)
	}
	got, err := c.Bookmarks(ctx)
	if err != nil || len(got) != 2 {
		t.Errorf("bookmarks = %+v, %v", got, err)
	}
}

// TestBookmarkLegacyFallbackLive checks a server without the compat
// feature gets bookmarks in private XML storage too, one whose PEP can't
// keep them private only there, and one with it only in PEP (XEP-0479
// footnote 54).
func TestBookmarkLegacyFallbackLive(t *testing.T) {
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
	account, err := c.ownInfo(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if account.features[compatFeature] {
		t.Skip("the server keeps the two stores the same")
	}
	withFeatures := func(change func(map[string]bool)) {
		features := maps.Clone(account.features)
		change(features)
		c.mu.Lock()
		c.account = &accountInfo{pep: account.pep, features: features}
		c.mu.Unlock()
	}
	inLegacy := func(room string) bool {
		legacy, err := c.LegacyBookmarks(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(legacy, func(b Bookmark) bool { return b.Room == room })
	}
	inPEP := func(room string) bool {
		var found bool
		iter := bookmarks.Fetch(ctx, c.session)
		for iter.Next() {
			found = found || iter.Bookmark().JID.String() == room
		}
		iter.Close()
		return found
	}

	const both = "both@conference.localhost"
	if err := c.PublishBookmark(ctx, Bookmark{Room: both, Nick: "n", Autojoin: true}); err != nil {
		t.Fatalf("publishing: %v", err)
	}
	if !inPEP(both) || !inLegacy(both) {
		t.Errorf("without compat: in PEP %v, in private storage %v", inPEP(both), inLegacy(both))
	}

	const legacyOnly = "legacy@conference.localhost"
	withFeatures(func(f map[string]bool) { delete(f, publishOptionsFeature) })
	if err := c.PublishBookmark(ctx, Bookmark{Room: legacyOnly, Autojoin: true}); err != nil {
		t.Fatalf("publishing without publish-options: %v", err)
	}
	if inPEP(legacyOnly) || !inLegacy(legacyOnly) {
		t.Errorf("without publish-options: in PEP %v, in private storage %v", inPEP(legacyOnly), inLegacy(legacyOnly))
	}
	got, err := c.Bookmarks(ctx)
	if err != nil || !slices.ContainsFunc(got, func(b Bookmark) bool { return b.Room == legacyOnly }) {
		t.Errorf("bookmarks without publish-options = %+v, %v", got, err)
	}

	const pepOnly = "pep@conference.localhost"
	withFeatures(func(f map[string]bool) { f[compatFeature] = true })
	if err := c.PublishBookmark(ctx, Bookmark{Room: pepOnly, Autojoin: true}); err != nil {
		t.Fatalf("publishing with compat: %v", err)
	}
	if !inPEP(pepOnly) || inLegacy(pepOnly) {
		t.Errorf("with compat: in PEP %v, in private storage %v", inPEP(pepOnly), inLegacy(pepOnly))
	}
}
