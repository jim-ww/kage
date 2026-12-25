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

// TestResyncRecoversSkippedMessage checks a resync walk decrypts a message
// an earlier sync skipped, from the ratchet's skipped-message key a later
// message left behind, and leaves the stored MAM cursor alone.
func TestResyncRecoversSkippedMessage(t *testing.T) {
	aliceAcc := newAccount(t)
	bobAcc := newAccount(t)
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()

	_, bobDB, err := storage.Open(filepath.Join(t.TempDir(), "bob.db"))
	if err != nil {
		t.Fatal(err)
	}
	bobSess := &accountSession{account: config.Account{JID: bobAcc.jid, Password: bobAcc.pw}, db: bobDB, tlsConfig: tlsConfig}
	bobClient, err := xmpp.Dial(ctx, bobAcc.jid, bobAcc.pw, tlsConfig)
	if err != nil {
		t.Fatalf("dial bob: %v", err)
	}
	t.Cleanup(func() { bobClient.Close() })
	bobSess.client.Store(bobClient)
	setupOmemo(ctx, bobSess)
	bob := &adapter{sessions: []*accountSession{bobSess}}

	_, aliceDB, err := storage.Open(filepath.Join(t.TempDir(), "alice.db"))
	if err != nil {
		t.Fatal(err)
	}
	aliceSess := &accountSession{account: config.Account{JID: aliceAcc.jid, Password: aliceAcc.pw}, db: aliceDB, tlsConfig: tlsConfig}
	aliceClient, err := xmpp.Dial(ctx, aliceAcc.jid, aliceAcc.pw, tlsConfig)
	if err != nil {
		t.Fatalf("dial alice: %v", err)
	}
	t.Cleanup(func() { aliceClient.Close() })
	aliceSess.client.Store(aliceClient)
	setupOmemo(ctx, aliceSess)
	alice := &adapter{sessions: []*accountSession{aliceSess}}

	since := time.Now().Add(-time.Second)
	// deliver hands the archived copy of id to sess's live path, as if it
	// had been pushed to it.
	deliver := func(sess *accountSession, client *xmpp.Client, peer, id string) {
		t.Helper()
		// The send went out on the other account's stream, so the archive
		// may not have it yet.
		var am xmpp.ArchivedMessage
		var err error
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(100 * time.Millisecond) {
			if am, err = findArchivedByID(ctx, t, client, peer, id, since); err == nil || time.Now().After(deadline) {
				break
			}
		}
		if err != nil {
			t.Fatal(err)
		}
		dispatchEvent(ctx, nil, 0, sess, xmpp.MessageEvent{ID: am.ID, From: am.From, To: am.To, SentAt: am.SentAt, EncryptedV1: am.EncryptedV1})
	}
	send := func(a *adapter, to, body string) string {
		t.Helper()
		id, err := a.send(ctx, 0, to, body, ui.SendOptions{})
		if err != nil {
			t.Fatalf("send %q: %v", body, err)
		}
		return id
	}

	// A session both ways, so what follows are plain ratchet messages, not
	// prekey ones.
	deliver(bobSess, bobClient, aliceAcc.jid, send(alice, bobAcc.jid, "hello"))
	deliver(aliceSess, aliceClient, bobAcc.jid, send(bob, aliceAcc.jid, "hi"))

	missed := send(alice, bobAcc.jid, "missed message")
	deliver(bobSess, bobClient, aliceAcc.jid, send(alice, bobAcc.jid, "later message"))

	if n, err := syncArchiveForContact(ctx, nil, 0, bobSess, bobClient, aliceAcc.jid, mamCursor{}, true, false); err != nil || n < 1 {
		t.Errorf("resync recovered %d messages (err %v), want at least 1", n, err)
	}

	rows, err := bobDB.ListMessagesByRoster(ctx, storage.ListMessagesByRosterParams{
		AccountJid: bobAcc.jid, RosterJid: nullString(aliceAcc.jid), StanzaType: "chat",
	})
	if err != nil {
		t.Fatal(err)
	}
	var bodies []string
	for _, r := range rows {
		if r.Idattr.String == missed {
			bodies = append(bodies, r.Body.String)
		}
	}
	if len(bodies) != 1 || bodies[0] != "missed message" {
		t.Errorf("missed message stored as %q, want it once, decrypted", bodies)
	}

	cursors, err := bobDB.ListMamSyncCursors(ctx, bobAcc.jid)
	if err != nil {
		t.Fatal(err)
	}
	if len(cursors) != 0 {
		t.Errorf("resync stored MAM cursors %+v, want none", cursors)
	}
}
