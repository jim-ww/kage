//go:build integration

package xmpp

import (
	"context"
	"testing"
	"time"
)

// TestStreamMgmtAgainstProsody: a message alice sends is acknowledged by the
// server, and bob, who got it, has it counted as handled.
func TestStreamMgmtAgainstProsody(t *testing.T) {
	ctx := context.Background()
	alice, err := Dial(ctx, "alice@localhost", "alicepw", devtestTLSConfig(t))
	if err != nil {
		t.Fatalf("dial alice: %v", err)
	}
	defer alice.Close()
	bob, err := Dial(ctx, "bob@localhost", "bobpw", devtestTLSConfig(t))
	if err != nil {
		t.Fatalf("dial bob: %v", err)
	}
	defer bob.Close()

	id, err := alice.Send(ctx, "bob@localhost", "acknowledge this", SendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitForMessage(t, bob, id, 10*time.Second)

	deadline := time.Now().Add(10 * time.Second)
	for {
		alice.sm.mu.Lock()
		on, acked, unacked := alice.sm.outOn && alice.sm.inOn, alice.sm.acked, len(alice.sm.unacked)
		alice.sm.mu.Unlock()
		if on && acked > 0 && unacked == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("alice: counting %v, %d acknowledged, %d not", on, acked, unacked)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if h, ok := bob.sm.receivedCount(); !ok || h == 0 {
		t.Errorf("bob: receivedCount() = %d, %v", h, ok)
	}
}
