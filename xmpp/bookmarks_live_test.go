//go:build integration

package xmpp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/xml"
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
