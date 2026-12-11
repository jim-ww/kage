//go:build integration

package main

import (
	"context"
	"testing"
	"time"

	omemolib "github.com/jim-ww/omemo-go"

	kageomemo "github.com/jim-ww/kage/crypto/omemo"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
)

// TestBundleRepublishedOncePreKeyUsed checks that once a message builds a
// session with one of our one-time prekeys, the bundle we publish stops
// offering it (XEP-0384 §5.6).
func TestBundleRepublishedOncePreKeyUsed(t *testing.T) {
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	alice := newOmemoTestSession(ctx, t, "alice@localhost", "alicepw", tlsConfig)
	bob := newOmemoTestSession(ctx, t, "bob@localhost", "bobpw", tlsConfig)
	alice.roster.Store(&map[string]rosterEntry{"bob@localhost": {Subs: "both"}})
	a := &adapter{sessions: []*accountSession{alice}}
	if _, err := a.send(ctx, 0, "bob@localhost", "hi", ui.SendOptions{}); err != nil {
		t.Fatalf("send: %v", err)
	}
	if got, err := receiveOneChatMessage(ctx, t, bob); err != nil || got != "hi" {
		t.Fatalf("bob got %q, %v", got, err)
	}

	observer, err := xmpp.Dial(ctx, "alice@localhost", "alicepw", tlsConfig)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { observer.Close() })
	store := kageomemo.NewStore(bob.db, "bob@localhost", omemolib.ProtocolV1)
	dev := bob.omemoV1().LocalDevice()
	deadline := time.Now().Add(10 * time.Second)
	for {
		held, err := store.PreKeys(ctx)
		if err != nil {
			t.Fatal(err)
		}
		have := map[uint32]bool{}
		for _, pk := range held {
			have[pk.ID] = true
		}
		published, err := observer.FetchOmemoBundleV1(ctx, dev)
		if err != nil {
			t.Fatalf("fetching bob's bundle: %v", err)
		}
		var used []uint32
		for _, pk := range published.PreKeys {
			if !have[pk.ID] {
				used = append(used, pk.ID)
			}
		}
		if len(used) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("bob's bundle still offers used prekeys %v", used)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
