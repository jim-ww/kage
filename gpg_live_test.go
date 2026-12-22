//go:build integration

package main

import (
	"context"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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
	aliceAcc := newAccount(t)
	ctx := context.Background()
	t.Setenv("GNUPGHOME", t.TempDir())
	alice := newGPGTestSession(ctx, t, aliceAcc.jid, aliceAcc.pw, "")
	const peer = "nobody@localhost"
	if err := alice.db.SetChatEncryptionMode(ctx, storage.SetChatEncryptionModeParams{AccountJid: aliceAcc.jid, RosterJid: peer, Mode: "gpg"}); err != nil {
		t.Fatal(err)
	}
	a := &adapter{sessions: []*accountSession{alice}, useGPG: true}
	_, err := a.send(ctx, 0, peer, "secret", ui.SendOptions{})
	if err == nil || !strings.Contains(err.Error(), "no OpenPGP key") {
		t.Fatalf("send = %v, want refused for want of a key", err)
	}
}

// genOpenPGPKey generates a key with User ID uid in the keyring at
// GNUPGHOME, returning its fingerprint.
func genOpenPGPKey(t *testing.T, uid string) string {
	t.Helper()
	if out, err := exec.Command("gpg", "--batch", "--passphrase", "", "--quick-gen-key", uid, "future-default", "default", "never").CombinedOutput(); err != nil {
		t.Fatalf("gpg --quick-gen-key: %v\n%s", err, out)
	}
	out, err := exec.Command("gpg", "--batch", "--list-keys", "--with-colons", uid).Output()
	if err != nil {
		t.Fatalf("gpg --list-keys: %v", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if f := strings.Split(line, ":"); len(f) > 9 && f[0] == "fpr" {
			return f[9]
		}
	}
	t.Fatal("no fingerprint for the generated key")
	return ""
}

// openPGPPair is alice and bob, each with a key of their own in one
// keyring, announced, in a gpg chat with each other.
func openPGPPair(ctx context.Context, t *testing.T, aliceAcc, bobAcc testAccount) (a *adapter, alice, bob *accountSession) {
	t.Helper()
	befriend(t, aliceAcc, bobAcc)
	t.Setenv("GNUPGHOME", t.TempDir())
	t.Cleanup(func() { exec.Command("gpgconf", "--kill", "gpg-agent").Run() })
	alice = newGPGTestSession(ctx, t, aliceAcc.jid, aliceAcc.pw, genOpenPGPKey(t, "xmpp:"+aliceAcc.jid))
	bob = newGPGTestSession(ctx, t, bobAcc.jid, bobAcc.pw, genOpenPGPKey(t, "xmpp:"+bobAcc.jid))
	for _, s := range []*accountSession{alice, bob} {
		publishOwnGPGKey(ctx, s)
		t.Cleanup(func() {
			if err := s.client.Load().WithdrawOpenPGPKey(context.Background(), s.account.GPGKeyID); err != nil {
				t.Logf("withdrawing %s's key: %v", s.account.JID, err)
			}
		})
	}
	for _, c := range [][2]*accountSession{{alice, bob}, {bob, alice}} {
		if err := c[0].db.SetChatEncryptionMode(ctx, storage.SetChatEncryptionModeParams{AccountJid: c[0].account.JID, RosterJid: c[1].account.JID, Mode: "gpg"}); err != nil {
			t.Fatal(err)
		}
	}
	return &adapter{sessions: []*accountSession{alice, bob}, useGPG: true}, alice, bob
}

// TestOpenPGPMessages: messages, a reply and a correction go both ways
// signed and encrypted, to keys found over PEP (XEP-0373, XEP-0374).
func TestOpenPGPMessages(t *testing.T) {
	aliceAcc := newAccount(t)
	bobAcc := newAccount(t)
	ctx := context.Background()
	a, alice, bob := openPGPPair(ctx, t, aliceAcc, bobAcc)

	id, err := a.send(ctx, 0, bobAcc.jid, "hello bob", ui.SendOptions{})
	if err != nil {
		t.Fatalf("alice sending: %v", err)
	}
	if got := receiveNthChatMessage(ctx, t, bob, aliceAcc.jid, 1); got != "hello bob" {
		t.Fatalf("bob got %q", got)
	}
	rows, _ := bob.db.ListMessagesByRoster(ctx, storage.ListMessagesByRosterParams{AccountJid: bobAcc.jid, RosterJid: nullString(aliceAcc.jid)})
	if !rows[0].E2eencrypted || rows[0].E2eemethod.String != "gpg" {
		t.Errorf("bob's row = %+v, want it encrypted with gpg", rows[0])
	}

	if _, err := a.send(ctx, 1, aliceAcc.jid, "hi alice", ui.SendOptions{ReplyToID: id, QuotedBody: "hello bob"}); err != nil {
		t.Fatalf("bob replying: %v", err)
	}
	if got := receiveNthChatMessage(ctx, t, alice, bobAcc.jid, 2); got != "hi alice" {
		t.Fatalf("alice got %q", got)
	}
	rows, _ = alice.db.ListMessagesByRoster(ctx, storage.ListMessagesByRosterParams{AccountJid: aliceAcc.jid, RosterJid: nullString(bobAcc.jid)})
	if last := rows[len(rows)-1]; last.Replytoidattr.String != id {
		t.Errorf("alice's row replies to %q, want %q", last.Replytoidattr.String, id)
	}

	if _, err := a.send(ctx, 0, bobAcc.jid, "hello, bob", ui.SendOptions{ReplaceID: id}); err != nil {
		t.Fatalf("alice correcting: %v", err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		select {
		case ev := <-bob.client.Load().Events():
			dispatchEvent(ctx, nil, 0, bob, ev)
		case <-time.After(time.Second):
		}
		rows, _ := bob.db.ListMessagesByRoster(ctx, storage.ListMessagesByRosterParams{AccountJid: bobAcc.jid, RosterJid: nullString(aliceAcc.jid)})
		if len(rows) == 2 && rows[0].Body.String == "hello, bob" && rows[0].Edited {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("bob's rows = %+v, want the message corrected", rows)
		}
	}
}

// TestOpenPGPForgedAndBlocked: a message signed by a key its sender
// doesn't announce isn't shown, nor one by a key the user blocked, and a
// contact whose only key is blocked gets nothing (XEP-0373 §3.2, §9).
func TestOpenPGPForgedAndBlocked(t *testing.T) {
	aliceAcc := newAccount(t)
	bobAcc := newAccount(t)
	ctx := context.Background()
	a, alice, bob := openPGPPair(ctx, t, aliceAcc, bobAcc)
	mallory := genOpenPGPKey(t, "xmpp:mallory@localhost")

	sealed, err := xmpp.SealSigncrypt(xmpp.EnvelopeContent{Body: "forged"}, bobAcc.jid)
	if err != nil {
		t.Fatal(err)
	}
	ct, err := alice.gpg.SignEncrypt(sealed, mallory, []string{bob.account.GPGKeyID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := alice.client.Load().Send(ctx, bobAcc.jid, "", xmpp.SendOptions{OpenPGP: ct}); err != nil {
		t.Fatal(err)
	}
	if got := receiveNthChatMessage(ctx, t, bob, aliceAcc.jid, 1); !strings.Contains(got, "doesn't announce") {
		t.Fatalf("bob got %q, want it refused", got)
	}

	keys, err := a.PeerOpenPGPKeys(1, aliceAcc.jid)
	if err != nil || len(keys.Keys) != 1 || keys.Keys[0].Fingerprint != alice.account.GPGKeyID || !keys.Keys[0].Announced {
		t.Fatalf("bob lists alice's keys as %+v, %v", keys.Keys, err)
	}
	if err := a.SetOpenPGPKeyTrust(1, aliceAcc.jid, alice.account.GPGKeyID, ui.DeviceBlocked); err != nil {
		t.Fatal(err)
	}
	if _, err := a.send(ctx, 0, bobAcc.jid, "blocked", ui.SendOptions{}); err != nil {
		t.Fatalf("alice sending: %v", err)
	}
	if got := receiveNthChatMessage(ctx, t, bob, aliceAcc.jid, 2); !strings.Contains(got, "which you blocked") {
		t.Fatalf("bob got %q, want it refused", got)
	}
	if _, err := a.send(ctx, 1, aliceAcc.jid, "to nobody", ui.SendOptions{}); err == nil || !strings.Contains(err.Error(), "no OpenPGP key") {
		t.Fatalf("bob sending to alice's blocked key: %v, want refused", err)
	}
}

// TestOpenPGPKeyEnforcement: our key, taken off the announced ones by
// another client, is announced again (XEP-0373 §6.3), and a contact's
// key change reaches us as a push (§4.5).
func TestOpenPGPKeyEnforcement(t *testing.T) {
	aliceAcc := newAccount(t)
	bobAcc := newAccount(t)
	ctx := context.Background()
	_, alice, bob := openPGPPair(ctx, t, aliceAcc, bobAcc)
	if _, _, err := openPGPRecipients(ctx, bob, aliceAcc.jid); err != nil {
		t.Fatal(err)
	}

	other, err := xmpp.Dial(ctx, aliceAcc.jid, aliceAcc.pw, devtestTLSConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := other.WithdrawOpenPGPKey(ctx, alice.account.GPGKeyID); err != nil {
		t.Fatal(err)
	}

	announced := func() bool {
		keys, err := other.FetchOpenPGPKeyMetadata(ctx, aliceAcc.jid)
		return err == nil && slices.ContainsFunc(keys, func(k xmpp.OpenPGPKeyMetadata) bool { return k.Fingerprint == alice.account.GPGKeyID })
	}
	unannounced := func() bool {
		rows, _ := bob.db.ListOpenPGPKeys(ctx, storage.ListOpenPGPKeysParams{AccountJid: bobAcc.jid, Jid: aliceAcc.jid})
		return len(rows) == 1 && !rows[0].Announced
	}
	sawWithdrawn, reannounced := false, false
	deadline := time.After(15 * time.Second)
	for !(sawWithdrawn && reannounced) {
		select {
		case ev := <-alice.client.Load().Events():
			dispatchEvent(ctx, nil, 0, alice, ev)
		case ev := <-bob.client.Load().Events():
			dispatchEvent(ctx, nil, 1, bob, ev)
		case <-time.After(200 * time.Millisecond):
		case <-deadline:
			t.Fatalf("bob saw the key withdrawn: %v; alice announced it again: %v", sawWithdrawn, reannounced)
		}
		sawWithdrawn = sawWithdrawn || unannounced()
		reannounced = reannounced || sawWithdrawn && announced()
	}
}
