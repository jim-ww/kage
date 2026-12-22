//go:build integration

package xmpp

import (
	"context"
	"testing"
	"time"
)

// TestChatStateSendReceive verifies the XEP-0085 chat state notification
// round-trips over a real connection: alice sends "composing" to bob, bob's
// Events channel receives a ChatStateEvent with that state, and stopping
// (active) round-trips the same way.
func TestChatStateSendReceive(t *testing.T) {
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

	if err := alice.SendChatState(ctx, bobAcc.jid, ChatStateComposing, SendOptions{}); err != nil {
		t.Fatalf("SendChatState(composing): %v", err)
	}
	ev := waitForChatState(t, bob, 5*time.Second)
	if ev.State != ChatStateComposing {
		t.Fatalf("got state %v, want ChatStateComposing", ev.State)
	}

	if err := alice.SendChatState(ctx, bobAcc.jid, ChatStateActive, SendOptions{}); err != nil {
		t.Fatalf("SendChatState(active): %v", err)
	}
	ev = waitForChatState(t, bob, 5*time.Second)
	if ev.State != ChatStateActive {
		t.Fatalf("got state %v, want ChatStateActive", ev.State)
	}
}

// waitForChatState reads bob's Events channel until a ChatStateEvent shows
// up (other event types, like our own presence broadcast, are ignored) or
// the timeout elapses.
func waitForChatState(t *testing.T, c *Client, timeout time.Duration) ChatStateEvent {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case ev, ok := <-c.Events():
			if !ok {
				t.Fatal("events channel closed before a ChatStateEvent arrived")
			}
			if cs, ok := ev.(ChatStateEvent); ok {
				return cs
			}
		case <-deadline:
			t.Fatal("timed out waiting for a ChatStateEvent")
		}
	}
}
