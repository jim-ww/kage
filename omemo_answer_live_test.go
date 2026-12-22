//go:build integration

package main

import (
	"context"
	"testing"
	"time"

	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
)

// TestKeyExchangeAnswered checks a message that builds a session gets an
// empty message back from the device it was for (XEP-0384 §6).
func TestKeyExchangeAnswered(t *testing.T) {
	aliceAcc := newAccount(t)
	bobAcc := newAccount(t)
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	alice := newOmemoTestSession(ctx, t, aliceAcc.jid, aliceAcc.pw, tlsConfig)
	bob := newOmemoTestSession(ctx, t, bobAcc.jid, bobAcc.pw, tlsConfig)
	alice.roster.Store(&map[string]rosterEntry{bobAcc.jid: {Subs: "both"}})
	a := &adapter{sessions: []*accountSession{alice}}
	if _, err := a.send(ctx, 0, bobAcc.jid, "hi", ui.SendOptions{}); err != nil {
		t.Fatalf("send: %v", err)
	}
	if got, err := receiveOneChatMessage(ctx, t, bob); err != nil || got != "hi" {
		t.Fatalf("bob got %q, %v", got, err)
	}

	bobDev := bob.omemoV1().LocalDevice()
	aliceDev := alice.omemoV1().LocalDevice()
	deadline := time.After(15 * time.Second)
	for {
		select {
		case ev := <-alice.client.Load().Events():
			msg, ok := ev.(xmpp.MessageEvent)
			if !ok || msg.EncryptedV1 == nil {
				continue
			}
			enc, err := xmpp.DecodeOmemoMessageV1(msg.EncryptedV1, bobAcc.jid)
			if err != nil {
				t.Fatal(err)
			}
			if enc.Sender.ID != bobDev.ID || enc.Payload != nil {
				continue
			}
			if len(enc.Keys) != 1 || enc.Keys[0].Device != aliceDev.ID {
				t.Fatalf("the answer has keys %+v, want one, for alice's device", enc.Keys)
			}
			if _, err := alice.omemoV1().DecryptMessage(ctx, enc); err != nil {
				t.Fatalf("alice can't read the answer: %v", err)
			}
			return
		case <-deadline:
			t.Fatal("no empty message came back from bob's device")
		}
	}
}
