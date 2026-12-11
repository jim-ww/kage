//go:build integration

package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
)

// newGPGTestSession is jid's session with gpg on, its keyring at
// GNUPGHOME, keyID its own key ("" for none).
func newGPGTestSession(ctx context.Context, t *testing.T, jid, pass, keyID string) *accountSession {
	t.Helper()
	client, err := xmpp.Dial(ctx, jid, pass, devtestTLSConfig(t))
	if err != nil {
		t.Fatalf("dial %s: %v", jid, err)
	}
	t.Cleanup(func() { client.Close() })
	_, q, err := storage.Open(filepath.Join(t.TempDir(), "gpg-test.db"))
	if err != nil {
		t.Fatalf("open storage for %s: %v", jid, err)
	}
	sess := &accountSession{account: config.Account{JID: jid, GPGKeyID: keyID}, db: q, useGPG: true}
	sess.client.Store(client)
	return sess
}

// TestGPGChatWithoutKeyRefusesToSend: a gpg chat whose peer has no key
// sends nothing, rather than the message in plaintext.
func TestGPGChatWithoutKeyRefusesToSend(t *testing.T) {
	ctx := context.Background()
	t.Setenv("GNUPGHOME", t.TempDir())
	alice := newGPGTestSession(ctx, t, "alice@localhost", "alicepw", "")
	const peer = "nobody@localhost"
	if err := alice.db.SetChatEncryptionMode(ctx, storage.SetChatEncryptionModeParams{AccountJid: "alice@localhost", RosterJid: peer, Mode: "gpg"}); err != nil {
		t.Fatal(err)
	}
	a := &adapter{sessions: []*accountSession{alice}, useGPG: true}
	_, err := a.send(ctx, 0, peer, "secret", ui.SendOptions{})
	if err == nil || !strings.Contains(err.Error(), "no OpenPGP key") {
		t.Fatalf("send = %v, want refused for want of a key", err)
	}
}
