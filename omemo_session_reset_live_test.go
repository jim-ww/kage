//go:build integration

package main

import (
	"context"
	"testing"
	"time"

	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
)

// TestResetOmemoSession checks a session reset by hand builds a new one the
// other side follows: messages still get through both ways after it.
func TestResetOmemoSession(t *testing.T) {
	aliceAcc := newAccount(t)
	bobAcc := newAccount(t)
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	alice := newOmemoTestSession(ctx, t, aliceAcc.jid, aliceAcc.pw, tlsConfig)
	bob := newOmemoTestSession(ctx, t, bobAcc.jid, bobAcc.pw, tlsConfig)
	alice.roster.Store(&map[string]rosterEntry{bobAcc.jid: {Subs: "both"}})
	bob.roster.Store(&map[string]rosterEntry{aliceAcc.jid: {Subs: "both"}})
	a := &adapter{sessions: []*accountSession{alice}}
	b := &adapter{sessions: []*accountSession{bob}}

	if _, err := a.send(ctx, 0, bobAcc.jid, "before", ui.SendOptions{}); err != nil {
		t.Fatalf("send: %v", err)
	}
	if got, err := receiveOneChatMessage(ctx, t, bob); err != nil || got != "before" {
		t.Fatalf("bob got %q, %v", got, err)
	}

	dev := bob.omemoV1().LocalDevice()
	if err := a.ResetOmemoSession(0, bobAcc.jid, ui.OmemoDevice{Protocol: "v1", ID: uint32(dev.ID)}); err != nil {
		t.Fatalf("ResetOmemoSession: %v", err)
	}

	if _, err := a.send(ctx, 0, bobAcc.jid, "after", ui.SendOptions{}); err != nil {
		t.Fatalf("send after reset: %v", err)
	}
	if got := receiveNthChatMessage(ctx, t, bob, aliceAcc.jid, 2); got != "after" {
		t.Fatalf("after the reset bob got %q", got)
	}
	if _, err := b.send(ctx, 0, aliceAcc.jid, "back", ui.SendOptions{}); err != nil {
		t.Fatalf("bob's send: %v", err)
	}
	if got := receiveNthChatMessage(ctx, t, alice, bobAcc.jid, 3); got != "back" {
		t.Fatalf("alice got %q", got)
	}
}

// receiveNthChatMessage runs sess's incoming events through the daemon
// until its chat with peer holds n messages, returning the last one's body.
func receiveNthChatMessage(ctx context.Context, t *testing.T, sess *accountSession, peer string, n int) string {
	t.Helper()
	events := sess.client.Load().Events()
	deadline := time.After(15 * time.Second)
	for {
		select {
		case ev := <-events:
			dispatchEvent(ctx, nil, 0, sess, ev)
			rows, err := sess.db.ListMessagesByRoster(ctx, storage.ListMessagesByRosterParams{AccountJid: sess.account.JID, RosterJid: nullString(peer)})
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) >= n {
				return rows[len(rows)-1].Body.String
			}
		case <-deadline:
			t.Fatalf("timed out waiting for message %d from %s", n, peer)
		}
	}
}
