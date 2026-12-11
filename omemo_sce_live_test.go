//go:build integration

package main

import (
	"context"
	"crypto/tls"
	"strings"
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
	clearOmemo2DeviceLists(ctx, t, tlsConfig)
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

// clearOmemo2DeviceLists empties alice's and bob's OMEMO 2 device lists:
// devices earlier runs left on them would each be encrypted for.
func clearOmemo2DeviceLists(ctx context.Context, t *testing.T, tlsConfig *tls.Config) {
	t.Helper()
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
}

// TestOmemo2OptOut checks a contact's opt-out is shown, holds back OMEMO
// messages to them until the chat's encryption is chosen again, and that
// writing encrypted again takes it back (XEP-0384 §5.7).
func TestOmemo2OptOut(t *testing.T) {
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	clearOmemo2DeviceLists(ctx, t, tlsConfig)
	alice := newOmemoTestSession(ctx, t, "alice@localhost", "alicepw", tlsConfig)
	bob := newOmemoTestSession(ctx, t, "bob@localhost", "bobpw", tlsConfig)
	bob.roster.Store(&map[string]rosterEntry{"alice@localhost": {Subs: "both"}})
	b := &adapter{sessions: []*accountSession{bob}}

	payload, err := xmpp.SealEnvelope(xmpp.EnvelopeContent{OptOut: true, OptOutReason: "compliance"}, "alice@localhost", "bob@localhost")
	if err != nil {
		t.Fatal(err)
	}
	enc, _, err := alice.omemoV2().EncryptMessage(ctx, "bob@localhost", payload)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := alice.client.Load().Send(ctx, "bob@localhost", "", xmpp.SendOptions{Encrypted: xmpp.EncodeOmemoMessage(enc)}); err != nil {
		t.Fatal(err)
	}
	got, err := receiveOneChatMessage(ctx, t, bob)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "asked to get unencrypted messages instead: compliance") {
		t.Errorf("bob sees %q", got)
	}

	if _, err := b.send(ctx, 0, "alice@localhost", "still encrypted?", ui.SendOptions{}); err == nil {
		t.Fatal("an OMEMO message went to alice after her opt-out")
	}
	if err := b.SetChatEncryption(0, "alice@localhost", "omemo-v1"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.send(ctx, 0, "alice@localhost", "chosen", ui.SendOptions{}); err != nil {
		t.Errorf("choosing the chat's encryption didn't let messages go: %v", err)
	}

	if err := bob.db.SetOmemoOptOut(ctx, storage.SetOmemoOptOutParams{AccountJid: "bob@localhost", RosterJid: "alice@localhost"}); err != nil {
		t.Fatal(err)
	}
	a := &adapter{sessions: []*accountSession{alice}}
	alice.roster.Store(&map[string]rosterEntry{"bob@localhost": {Subs: "both"}})
	if _, err := a.send(ctx, 0, "bob@localhost", "back to encrypting", ui.SendOptions{}); err != nil {
		t.Fatal(err)
	}
	receiveNthChatMessage(ctx, t, bob, "alice@localhost", 3)
	if _, err := bob.db.GetOmemoOptOut(ctx, storage.GetOmemoOptOutParams{AccountJid: "bob@localhost", RosterJid: "alice@localhost"}); err == nil {
		t.Error("an OMEMO message from alice didn't take her opt-out back")
	}
}
