//go:build integration

package main

import (
	"context"
	"testing"

	omemolib "github.com/jim-ww/omemo-go"

	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
)

// TestOmemo2MessageIsEnvelope sends an OMEMO 2 message the way the daemon
// does and reads it the way it does: what's encrypted is an SCE envelope
// (XEP-0384 §5.5.1), and its body is what the receiver gets.
func TestOmemo2MessageIsEnvelope(t *testing.T) {
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	// Devices earlier runs left on the lists would each be encrypted for.
	for _, acct := range [][2]string{{"alice@localhost", "alicepw"}, {"bob@localhost", "bobpw"}} {
		c, err := xmpp.Dial(ctx, acct[0], acct[1], tlsConfig)
		if err != nil {
			t.Fatalf("dial %s: %v", acct[0], err)
		}
		if err := c.PublishOmemoDeviceList(ctx, omemolib.DeviceList{JID: acct[0]}); err != nil {
			t.Fatalf("clearing %s's device list: %v", acct[0], err)
		}
		c.Close()
	}
	alice := newOmemoTestSession(ctx, t, "alice@localhost", "alicepw", tlsConfig)
	bob := newOmemoTestSession(ctx, t, "bob@localhost", "bobpw", tlsConfig)
	if alice.omemoV2() == nil || bob.omemoV2() == nil {
		t.Fatal("omemo 2 isn't set up")
	}
	alice.roster.Store(&map[string]rosterEntry{"bob@localhost": {Subs: "both"}})
	if err := alice.db.SetChatEncryptionMode(ctx, storage.SetChatEncryptionModeParams{
		AccountJid: "alice@localhost", RosterJid: "bob@localhost", Mode: "omemo-v2",
	}); err != nil {
		t.Fatal(err)
	}
	a := &adapter{sessions: []*accountSession{alice}}

	const text = "hello <in> an envelope & all"
	if _, err := a.send(ctx, 0, "bob@localhost", text, ui.SendOptions{}); err != nil {
		t.Fatalf("send: %v", err)
	}
	got, err := receiveOneChatMessage(ctx, t, bob)
	if err != nil {
		t.Fatalf("receive: %v", err)
	}
	if got != text {
		t.Errorf("bob got %q, want %q", got, text)
	}
}
