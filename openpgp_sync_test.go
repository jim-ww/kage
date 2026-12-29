package main

import (
	"context"
	"encoding/base64"
	"os"
	"strings"
	"testing"

	"github.com/jim-ww/kage/crypto/gpg"
	"github.com/jim-ww/kage/storage"
)

// TestAnnouncedKeysStayOutOfUsersKeyring checks a contact's announced key
// is fetched into kage's keyring, not the user's, and again if it's gone
// from there.
func TestAnnouncedKeysStayOutOfUsersKeyring(t *testing.T) {
	newTestKeyring(t)
	fpr := genOpenPGPKey(t, "xmpp:"+carol)
	key, err := gpg.Encrypter{}.Export(fpr)
	if err != nil {
		t.Fatal(err)
	}
	newTestKeyring(t) // the user's, without carol's key

	o := newOnlineAccount(t)
	item := func(node, payload string) string {
		return `<pubsub xmlns='http://jabber.org/protocol/pubsub'><items node='` + node + `'><item id='1'>` + payload + `</item></items></pubsub>`
	}
	const node = "urn:xmpp:openpgp:0:public-keys"
	o.srv.answer = func(iq fakeStanza) (string, bool) {
		switch {
		case bareJID(iq.To) != carol:
			return "", false
		case strings.Contains(iq.Inner, node+":"+fpr):
			return iq.result(item(node+":"+fpr, `<pubkey xmlns='urn:xmpp:openpgp:0'><data>`+base64.StdEncoding.EncodeToString(key)+`</data></pubkey>`)), true
		case strings.Contains(iq.Inner, node):
			return iq.result(item(node, `<public-keys-list xmlns='urn:xmpp:openpgp:0'><pubkey-metadata v4-fingerprint='`+fpr+`' date='2026-01-01T00:00:00Z'/></public-keys-list>`)), true
		}
		return "", false
	}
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

	ctx := context.Background()
	check := func(when string) {
		t.Helper()
		if err := syncOpenPGPKeys(ctx, s, carol); err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		rows, err := o.db.ListOpenPGPKeys(ctx, storage.ListOpenPGPKeysParams{AccountJid: fakeUser, Jid: carol})
		if err != nil || len(rows) != 1 || rows[0].Fingerprint != fpr || !rows[0].Announced {
			t.Fatalf("%s: carol's keys are %+v, %v", when, rows, err)
		}
		if !s.gpg.Has(fpr) {
			t.Errorf("%s: kage hasn't got carol's key", when)
		}
		if (gpg.Encrypter{}).Has(fpr) {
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
