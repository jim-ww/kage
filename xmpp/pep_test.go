package xmpp

import (
	"errors"
	"testing"

	omemolib "github.com/jim-ww/omemo-go"
)

// TestPublishWithoutPEP: with no pubsub/pep identity on the account,
// nothing is published to it (XEP-0163 §6.1).
func TestPublishWithoutPEP(t *testing.T) {
	c := &Client{account: &accountInfo{features: map[string]bool{}}}
	ctx := t.Context()
	for name, err := range map[string]error{
		"openpgp key": c.PublishOpenPGPKey(ctx, "1357B01865B2503C18453D208CAC2A9678548E35", []byte{1}),
		"bookmark":    c.PublishBookmark(ctx, Bookmark{Room: "room@muc.example.test"}),
		"device list": c.PublishOmemoDeviceList(ctx, omemolib.DeviceList{}),
		"bundle v1":   c.PublishOmemoBundleV1(ctx, omemolib.Bundle{}),
		"no avatar":   c.DeleteAvatar(ctx),
	} {
		if !errors.Is(err, ErrNoPEP) {
			t.Errorf("%s: %v, want ErrNoPEP", name, err)
		}
	}
	if _, err := c.PublishAvatar(ctx, AvatarImage{Data: []byte{1}, Type: "image/png", Width: 1, Height: 1}); !errors.Is(err, ErrNoPEP) {
		t.Errorf("avatar: %v, want ErrNoPEP", err)
	}
}

// TestBookmarkNeedsPublishOptions: bookmarks aren't stored in PEP when
// the server doesn't say it honours publish-options (XEP-0223 §3).
func TestBookmarkNeedsPublishOptions(t *testing.T) {
	c := &Client{account: &accountInfo{pep: true, features: map[string]bool{}}}
	if err := c.PublishBookmark(t.Context(), Bookmark{Room: "room@muc.example.test"}); !errors.Is(err, ErrNoPrivatePEP) {
		t.Errorf("PublishBookmark = %v, want ErrNoPrivatePEP", err)
	}
}

// TestPEPNodeDeletedOrPurged: a followed node deleted or purged is a
// change like any other (XEP-0060 §8.4.2, §8.5.2).
func TestPEPNodeDeletedOrPurged(t *testing.T) {
	for _, event := range []string{
		`<event xmlns="http://jabber.org/protocol/pubsub#event"><delete node="urn:xmpp:omemo:2:devices"/></event>`,
		`<event xmlns="http://jabber.org/protocol/pubsub#event"><purge node="urn:xmpp:omemo:2:devices"/></event>`,
	} {
		_, events := serveMessage(t, `<message xmlns="jabber:client" from="bob@example.test" to="alice@example.test/laptop">`+event+`</message>`)
		if len(events) != 1 || events[0] != (DeviceListChangedEvent{From: "bob@example.test", Protocol: omemolib.ProtocolV2}) {
			t.Errorf("%s: events = %+v", event, events)
		}
	}
}
