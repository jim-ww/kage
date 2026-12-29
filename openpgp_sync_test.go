package main

import (
	"context"
	"encoding/base64"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jim-ww/kage/crypto/gpg"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/xmpp"
)

// carolsKey is the OpenPGP key carol announces on a fakeServer.
type carolsKey struct {
	fpr string

	mu      sync.Mutex
	data    []byte
	date    string
	refused bool // the key isn't handed out, only announced
	fetched int
}

// publish has data announced as published on date.
func (k *carolsKey) publish(data []byte, date string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.data, k.date = data, date
}

func (k *carolsKey) refuse(refused bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.refused = refused
}

// fetches is how often the key was asked for, refusals included.
func (k *carolsKey) fetches() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.fetched
}

func (k *carolsKey) answer(iq fakeStanza) (string, bool) {
	const node = "urn:xmpp:openpgp:0:public-keys"
	item := func(node, payload string) string {
		return `<pubsub xmlns='http://jabber.org/protocol/pubsub'><items node='` + node + `'><item id='1'>` + payload + `</item></items></pubsub>`
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	switch {
	case bareJID(iq.To) != carol:
		return "", false
	case strings.Contains(iq.Inner, node+":"+k.fpr):
		k.fetched++
		if k.refused {
			return iq.fail("item-not-found"), true
		}
		return iq.result(item(node+":"+k.fpr, `<pubkey xmlns='urn:xmpp:openpgp:0'><data>`+base64.StdEncoding.EncodeToString(k.data)+`</data></pubkey>`)), true
	case strings.Contains(iq.Inner, node):
		return iq.result(item(node, `<public-keys-list xmlns='urn:xmpp:openpgp:0'><pubkey-metadata v4-fingerprint='`+k.fpr+`' date='`+k.date+`'/></public-keys-list>`)), true
	}
	return "", false
}

// startWithCarolsKey is a live session on a server where carol announces k.
func startWithCarolsKey(t *testing.T, k *carolsKey) *accountSession {
	t.Helper()
	o := newOnlineAccount(t)
	o.srv.answer = k.answer
	o.start(t)
	o.awaitOnline(t)
	var s *accountSession
	eventually(t, comeOnlineWait, "its session is live", func() bool {
		s, _ = o.a.session(0)
		if s == nil {
			return false
		}
		_, err := s.liveClient()
		return err == nil
	})
	return s
}

// syncCarolsKey syncs carol's keys, which must leave k announced.
func syncCarolsKey(t *testing.T, s *accountSession, k *carolsKey, when string) {
	t.Helper()
	ctx := context.Background()
	if err := syncOpenPGPKeys(ctx, s, carol); err != nil {
		t.Fatalf("%s: %v", when, err)
	}
	rows, err := s.db.ListOpenPGPKeys(ctx, storage.ListOpenPGPKeysParams{AccountJid: fakeUser, Jid: carol})
	if err != nil || len(rows) != 1 || rows[0].Fingerprint != k.fpr || !rows[0].Announced {
		t.Fatalf("%s: carol's keys are %+v, %v", when, rows, err)
	}
}

func exportKey(t *testing.T, fpr string) []byte {
	t.Helper()
	key, err := gpg.Encrypter{}.Export(fpr)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func runGPG(t *testing.T, args ...string) {
	t.Helper()
	if out, err := exec.Command("gpg", append([]string{"--batch", "--passphrase", ""}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("gpg %v: %v\n%s", args, err, out)
	}
}

// TestAnnouncedKeysStayOutOfUsersKeyring checks a contact's announced key
// is fetched into kage's keyring, not the user's, and again if it's gone
// from there.
func TestAnnouncedKeysStayOutOfUsersKeyring(t *testing.T) {
	newTestKeyring(t)
	k := &carolsKey{fpr: genOpenPGPKey(t, "xmpp:"+carol)}
	k.publish(exportKey(t, k.fpr), "2026-01-01T00:00:00Z")
	newTestKeyring(t) // the user's, without carol's key
	s := startWithCarolsKey(t, k)

	check := func(when string) {
		t.Helper()
		syncCarolsKey(t, s, k, when)
		if !s.gpg.Has(k.fpr) {
			t.Errorf("%s: kage hasn't got carol's key", when)
		}
		if (gpg.Encrypter{}).Has(k.fpr) {
			t.Errorf("%s: carol's key landed in the user's own keyring", when)
		}
	}
	check("first announced")

	keyring, err := contactKeyring()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(keyring); err != nil {
		t.Fatal(err)
	}
	check("deleted since")
}

// TestRepublishedKeyFetchedAgain: a contact's expired key they published
// again with a later expiry reads their messages and is written to, though
// the user's own keyring has the expired copy too. It's fetched only when
// its date changes, and the copy we have stays theirs if that fails.
func TestRepublishedKeyFetchedAgain(t *testing.T) {
	newTestKeyring(t)
	myKey := genOpenPGPKey(t, "xmpp:"+fakeUser)
	mine, myHome := exportKey(t, myKey), os.Getenv("GNUPGHOME")

	newTestKeyring(t) // carol's
	const uid = "xmpp:" + carol
	runGPG(t, "--faked-system-time", "20250101T000000", "--quick-gen-key", uid, "future-default", "default", "1d")
	k := &carolsKey{fpr: keyFingerprint(t, uid)}
	expired := exportKey(t, k.fpr)
	runGPG(t, "--quick-set-expire", k.fpr, "0")
	runGPG(t, "--quick-set-expire", k.fpr, "0", "*")
	extended := exportKey(t, k.fpr)
	if err := (gpg.Encrypter{}).Import(mine, myKey); err != nil {
		t.Fatal(err)
	}
	signcrypt, err := xmpp.SealSigncrypt(xmpp.EnvelopeContent{Body: "still me"}, fakeUser)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := gpg.Encrypter{}.SignEncrypt(signcrypt, k.fpr, []string{myKey})
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("GNUPGHOME", myHome)
	if err := (gpg.Encrypter{}).Import(expired, k.fpr); err != nil {
		t.Fatal(err)
	}
	k.publish(expired, "2025-01-01T00:00:00Z")
	s := startWithCarolsKey(t, k)
	read := func() (string, error) {
		content, _, err := readOpenPGP(context.Background(), s, openPGPMessage{data: sealed, from: carol + "/pc", to: fakeUser, sentAt: time.Now()})
		return content.Body, err
	}

	syncCarolsKey(t, s, k, "first announced")
	syncCarolsKey(t, s, k, "unchanged")
	if n := k.fetches(); n != 1 {
		t.Errorf("fetched %d times before it was published again, want once", n)
	}
	if body, err := read(); err == nil {
		t.Errorf("read %q signed by an expired key", body)
	}

	k.publish(extended, "2026-01-01T00:00:00Z")
	k.refuse(true)
	syncCarolsKey(t, s, k, "not handed out")
	k.refuse(false)
	if body, err := read(); err != nil || body != "still me" {
		t.Errorf("read %q, %v; want what carol wrote", body, err)
	}
	if _, err := s.gpg.SignEncrypt([]byte("hi"), myKey, []string{k.fpr}); err != nil {
		t.Errorf("writing to carol: %v", err)
	}
}
