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

// TestOmemo2MessageIsEnvelope sends OMEMO 2 messages the way the daemon
// does and reads them the way it does: what's encrypted is an SCE envelope
// (XEP-0384 §5.5.1), its body is what the receiver gets, and a correction
// or reply is one by what the envelope says (XEP-0420 §7).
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
	id, err := a.send(ctx, 0, "bob@localhost", text, ui.SendOptions{})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	got, err := receiveOneChatMessage(ctx, t, bob)
	if err != nil {
		t.Fatalf("receive: %v", err)
	}
	if got != text {
		t.Errorf("bob got %q, want %q", got, text)
	}

	// A correction and a reply say what they are inside the envelope.
	if _, err := a.send(ctx, 0, "bob@localhost", "corrected", ui.SendOptions{ReplaceID: id}); err != nil {
		t.Fatalf("send correction: %v", err)
	}
	if got, err := receiveOneChatMessage(ctx, t, bob); err != nil || got != "corrected" {
		t.Errorf("after the correction bob's last message is %q, %v; want corrected", got, err)
	}
	if _, err := a.send(ctx, 0, "bob@localhost", "an answer", ui.SendOptions{ReplyToID: id, QuotedBody: "corrected"}); err != nil {
		t.Fatalf("send reply: %v", err)
	}
	if _, err := receiveOneChatMessage(ctx, t, bob); err != nil {
		t.Fatalf("receive reply: %v", err)
	}
	rows, err := bob.db.ListMessagesByRoster(ctx, storage.ListMessagesByRosterParams{AccountJid: "bob@localhost", RosterJid: nullString("alice@localhost")})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("bob has %d messages, want the corrected one and the reply", len(rows))
	}
	if !rows[0].Edited || rows[0].Body.String != "corrected" {
		t.Errorf("first message = %q, edited %v; want corrected", rows[0].Body.String, rows[0].Edited)
	}
	if rows[1].Body.String != "an answer" || rows[1].Replytoidattr.String != id {
		t.Errorf("reply = %q to %q; want an answer to %q", rows[1].Body.String, rows[1].Replytoidattr.String, id)
	}
}
