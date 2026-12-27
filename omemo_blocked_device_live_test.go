//go:build integration

package main

import (
	"context"
	"testing"

	omemolib "github.com/jim-ww/omemo-go"

	"github.com/jim-ww/kage/ui"
)

// TestBlockedDeviceMessageHidden checks a message from a device the user
// blocked isn't shown, and the next one is once it's unblocked.
func TestBlockedDeviceMessageHidden(t *testing.T) {
	aliceAcc, bobAcc := newAccount(t), newAccount(t)
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	alice := newOmemoTestSession(ctx, t, aliceAcc.jid, aliceAcc.pw, tlsConfig)
	bob := newOmemoTestSession(ctx, t, bobAcc.jid, bobAcc.pw, tlsConfig)
	alice.roster.Store(&map[string]rosterEntry{bobAcc.jid: {Subs: "both"}})
	a := &adapter{sessions: []*accountSession{alice}}
	send := func(text string) (string, error) {
		t.Helper()
		if _, err := a.send(ctx, 0, bobAcc.jid, text, ui.SendOptions{}); err != nil {
			t.Fatalf("send: %v", err)
		}
		return receiveOneChatMessage(ctx, t, bob)
	}

	if got, err := send("hi"); err != nil || got != "hi" {
		t.Fatalf("bob got %q, %v", got, err)
	}
	store := bob.omemoStore(omemolib.ProtocolV1)
	aliceDevice := alice.omemoV1().LocalDevice()
	key, ok, err := store.RemoteIdentityKey(ctx, aliceDevice)
	if err != nil || !ok {
		t.Fatalf("alice's key: %v, %v", ok, err)
	}
	if err := store.SetTrust(ctx, aliceDevice, key, omemolib.TrustUntrusted); err != nil {
		t.Fatal(err)
	}
	if got, err := send("from a stolen phone"); err != nil || got != omemoFailureText(errDeviceBlocked) {
		t.Fatalf("bob got %q, %v, want it hidden", got, err)
	}
	if err := store.SetTrust(ctx, aliceDevice, key, omemolib.TrustTrusted); err != nil {
		t.Fatal(err)
	}
	if got, err := send("found it"); err != nil || got != "found it" {
		t.Fatalf("bob got %q, %v", got, err)
	}
}
