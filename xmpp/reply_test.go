//go:build integration

package xmpp

import (
	"context"
	"testing"
	"time"
)

// TestReplyToIDSurvivesLegacyOmemoMessage: a legacy OMEMO message's
// <reply/> is beside the payload, not encrypted, so it's read before any
// decryption (an empty envelope will do).
func TestReplyToIDSurvivesLegacyOmemoMessage(t *testing.T) {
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
		ReplyToID:   "original-msg-id",
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}

	me := waitForMessage(t, bob, id, 5*time.Second)
	if me.EncryptedV1 == nil {
		t.Fatal("MessageEvent.EncryptedV1 is nil, want the OMEMO envelope")
	}
	if me.ReplyToID != "original-msg-id" {
		t.Fatalf("ReplyToID = %q, want %q", me.ReplyToID, "original-msg-id")
	}
}
