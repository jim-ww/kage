//go:build integration

package xmpp

import (
	"context"
	"testing"
	"time"
)

// TestReplaceIDSurvivesLegacyOmemoMessage: a legacy OMEMO message's
// <replace/> is beside the payload, not encrypted, so it's read before any
// decryption (an empty envelope will do).
func TestReplaceIDSurvivesLegacyOmemoMessage(t *testing.T) {
	aliceAcc := newAccount(t)
	bobAcc := newAccount(t)
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()

	alice, err := Dial(ctx, aliceAcc.jid, aliceAcc.pw, tlsConfig)
	if err != nil {
		t.Fatalf("dial alice: %v", err)
	}
	defer alice.Close()
	bob, err := Dial(ctx, bobAcc.jid, bobAcc.pw, tlsConfig)
	if err != nil {
		t.Fatalf("dial bob: %v", err)
	}
	defer bob.Close()

	id, err := alice.Send(ctx, bobAcc.jid, "", SendOptions{
		EncryptedV1: &OmemoEncryptedElemV1{},
		ReplaceID:   "original-msg-id",
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}

	me := waitForMessage(t, bob, id, 5*time.Second)
	if me.EncryptedV1 == nil {
		t.Fatal("MessageEvent.EncryptedV1 is nil, want the OMEMO envelope")
	}
	if me.ReplaceID != "original-msg-id" {
		t.Fatalf("ReplaceID = %q, want %q", me.ReplaceID, "original-msg-id")
	}
}
