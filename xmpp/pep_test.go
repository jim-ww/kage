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
	if _, err := c.PublishAvatar(ctx, []byte{1}, "image/png", 1, 1); !errors.Is(err, ErrNoPEP) {
		t.Errorf("avatar: %v, want ErrNoPEP", err)
	}
}
