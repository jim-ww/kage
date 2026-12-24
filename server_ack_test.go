//go:build integration

package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
)

// ackTestSession is alice, connected, with a store whose chat with bob is
// unencrypted (no OMEMO setup needed), and the server's acknowledgements
// handled as listen would.
func ackTestSession(t *testing.T) (*adapter, *accountSession, *xmpp.Client, *storage.Queries, string, string) {
	t.Helper()
	aliceAcc := newAccount(t)
	bobAcc := newAccount(t)
	ctx := context.Background()
	client, err := xmpp.Dial(ctx, aliceAcc.jid, aliceAcc.pw, devtestTLSConfig(t))
	if err != nil {
		t.Fatalf("dial alice: %v", err)
	}
	t.Cleanup(func() { client.Close() })
	_, q, err := storage.Open(filepath.Join(t.TempDir(), "ack-test.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	if err := q.SetChatEncryptionMode(ctx, storage.SetChatEncryptionModeParams{
		AccountJid: aliceAcc.jid, RosterJid: bobAcc.jid, Mode: "none",
	}); err != nil {
		t.Fatalf("SetChatEncryptionMode: %v", err)
	}
	sess := &accountSession{account: config.Account{JID: aliceAcc.jid}, db: q}
	sess.client.Store(client)
	go func() {
		for ev := range client.Events() {
			if h, ok := ev.(xmpp.MessagesHandledEvent); ok {
				sess.markHandled(ctx, nil, 0, h.Messages)
			}
		}
	}()
	return &adapter{sessions: []*accountSession{sess}}, sess, client, q, aliceAcc.jid, bobAcc.jid
}

// TestServerAckMarksMessage: a sent message is marked ServerAcked once the
// server acknowledges handling it (XEP-0198 §4).
func TestServerAckMarksMessage(t *testing.T) {
	a, _, _, q, alice, bob := ackTestSession(t)
	ctx := context.Background()
	id, err := a.send(ctx, 0, bob, "hello bob", ui.SendOptions{})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		acked, err := messageServerAcked(ctx, q, alice, bob, id)
		if err != nil {
			t.Fatalf("checking ServerAcked: %v", err)
		}
		if acked {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("ServerAcked never became true within 3s of sending")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestServerAckByPing: without stream management, a ping's answer confirms
// what was sent before it.
func TestServerAckByPing(t *testing.T) {
	_, sess, _, q, alice, bob := ackTestSession(t)
	ctx := context.Background()
	insertSent(t, q, alice, bob, "pinged")
	sess.ackPending = []pendingAck{{to: bob, id: "pinged"}}
	sess.confirmPendingAcks(ctx, nil, 0)
	if acked, err := messageServerAcked(ctx, q, alice, bob, "pinged"); err != nil || !acked {
		t.Fatalf("ServerAcked = %v (err %v), want true after the ping's answer", acked, err)
	}
}

// TestServerAckFailedWhenStreamEnds: without stream management, a message
// whose stream ends before the ping confirming it is answered is marked
// failed, never ServerAcked.
func TestServerAckFailedWhenStreamEnds(t *testing.T) {
	_, sess, client, q, alice, bob := ackTestSession(t)
	ctx := context.Background()
	insertSent(t, q, alice, bob, "dropped")
	client.Kill()
	sess.ackPending = []pendingAck{{to: bob, id: "dropped"}}
	sess.confirmPendingAcks(ctx, nil, 0)
	rows, err := q.ListMessagesByRoster(ctx, storage.ListMessagesByRosterParams{AccountJid: alice, RosterJid: nullString(bob)})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Idattr.String == "dropped" && (r.Serveracked || !r.Sendfailed) {
			t.Fatalf("ServerAcked %v, failed %v; want failed", r.Serveracked, r.Sendfailed)
		}
	}
}

func insertSent(t *testing.T, q *storage.Queries, alice, bob, id string) {
	t.Helper()
	if _, err := q.InsertMessage(context.Background(), storage.InsertMessageParams{
		AccountJid: alice, Sent: true, ToAttr: nullString(bob), IDAttr: nullString(id),
		StanzaType: "chat", RosterJid: nullString(bob),
	}); err != nil {
		t.Fatal(err)
	}
}

// messageServerAcked looks up whether the message with idAttr id (sent by
// accountJID to rosterJID) has ServerAcked set, by re-reading it straight
// from storage the same way a fresh TUI attach would.
func messageServerAcked(ctx context.Context, q *storage.Queries, accountJID, rosterJID, id string) (bool, error) {
	rows, err := q.ListMessagesByRoster(ctx, storage.ListMessagesByRosterParams{
		AccountJid: accountJID,
		RosterJid:  nullString(rosterJID),
	})
	if err != nil {
		return false, err
	}
	for _, r := range rows {
		if r.Idattr.String == id {
			return r.Serveracked, nil
		}
	}
	return false, nil
}
