package main

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/zalando/go-keyring"
)

const (
	otherOwnFpr = "1357B01865B2503C18453D208CAC2A9678548E35"
	bogusOwnID  = "8CAC2A9678548E35"
)

// ownKeysNode is fakeUser's announced OpenPGP keys on a fakeServer, at first
// otherOwnFpr and bogusOwnID.
type ownKeysNode struct {
	mu        sync.Mutex
	announced []string // as last published, nil if never
	published []string // the fingerprints keys were published under
}

var (
	announcedFpr  = regexp.MustCompile(`v4-fingerprint=["']([^"']*)`)
	announcedDate = regexp.MustCompile(`<pubkey-metadata[^>]* date=["']([^"']*)`)
	keyNodeFpr    = regexp.MustCompile(`<publish[^>]* node=["']urn:xmpp:openpgp:0:public-keys:([^"']*)`)
)

func (n *ownKeysNode) answer(iq fakeStanza) (string, bool) {
	const node = "urn:xmpp:openpgp:0:public-keys"
	n.mu.Lock()
	defer n.mu.Unlock()
	switch {
	case strings.Contains(iq.Inner, "disco#info") && iq.To == fakeUser:
		return iq.result(`<query xmlns='http://jabber.org/protocol/disco#info'><identity category='pubsub' type='pep'/>` +
			`<feature var='http://jabber.org/protocol/pubsub#publish-options'/></query>`), true
	case !strings.Contains(iq.Inner, node):
		return "", false
	case iq.Type == "get":
		return iq.result(`<pubsub xmlns='http://jabber.org/protocol/pubsub'><items node='` + node + `'><item id='current'>` +
			`<public-keys-list xmlns='urn:xmpp:openpgp:0'><pubkey-metadata v4-fingerprint='` + otherOwnFpr + `' date='2026-01-01T00:00:00Z'/>` +
			`<pubkey-metadata v4-fingerprint='` + bogusOwnID + `' date='2026-01-01T00:00:00Z'/></public-keys-list></item></items></pubsub>`), true
	}
	if m := keyNodeFpr.FindStringSubmatch(iq.Inner); m != nil {
		n.published = append(n.published, m[1])
		return iq.result(""), true
	}
	for _, m := range announcedFpr.FindAllStringSubmatch(iq.Inner, -1) {
		n.announced = append(n.announced, m[1])
	}
	return iq.result(""), true
}

func (n *ownKeysNode) state() (published, announced []string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.published), slices.Clone(n.announced)
}

// TestOwnKeyAnnouncedByFingerprint: however gpg_key_id names our key, it's
// announced by its fingerprint, with our other keys but not with a key id
// announced earlier. The config stays as the user wrote it.
func TestOwnKeyAnnouncedByFingerprint(t *testing.T) {
	newTestKeyring(t)
	fpr := genOpenPGPKey(t, "xmpp:"+fakeUser)
	for name, id := range map[string]string{"key id": fpr[24:], "User ID": "xmpp:" + fakeUser, "fingerprint": fpr} {
		t.Run(name, func(t *testing.T) {
			o := newOnlineAccount(t)
			keys := &ownKeysNode{}
			o.srv.answer, o.a.useGPG = keys.answer, true
			o.account.GPGKeyID = id
			o.account = startupAccount(t, o.a.cfgPath, o.account)

			o.start(t)
			eventually(t, comeOnlineWait, "the key is announced", func() bool {
				_, announced := keys.state()
				return announced != nil
			})
			published, announced := keys.state()
			if !slices.Equal(published, []string{fpr}) || !slices.Equal(announced, []string{fpr, otherOwnFpr}) {
				t.Errorf("published %v and announced %v, want %s, with %s announced too", published, announced, fpr, otherOwnFpr)
			}
		})
	}
}

// TestUnchangedKeyKeepsItsDate: our key published again as it is keeps the
// date it was announced with, which has contacts fetch it again if it
// changes; one that changed since gets a new one.
func TestUnchangedKeyKeepsItsDate(t *testing.T) {
	newTestKeyring(t)
	k := &carolsKey{fpr: genOpenPGPKey(t, "xmpp:"+fakeUser)}
	const date = "2026-01-01T00:00:00Z"
	k.publish(exportKey(t, k.fpr), date)

	for _, changed := range []bool{false, true} {
		if changed {
			runGPG(t, "--quick-set-expire", k.fpr, "10y")
		}
		dates := make(chan string, 10)
		o := newOnlineAccount(t)
		o.a.useGPG, o.account.GPGKeyID = true, k.fpr
		o.srv.answer = func(iq fakeStanza) (string, bool) {
			const node = "urn:xmpp:openpgp:0:public-keys"
			switch {
			case iq.Type == "set" && strings.Contains(iq.Inner, node):
				if m := announcedDate.FindStringSubmatch(iq.Inner); m != nil {
					dates <- m[1]
				}
				return iq.result(""), true
			case strings.Contains(iq.Inner, node):
				iq.To = carol // whose keys k answers for
				return k.answer(iq)
			}
			return (&ownKeysNode{}).answer(iq)
		}
		o.start(t)
		select {
		case got := <-dates:
			if (got != date) != changed {
				t.Errorf("changed: %v: announced with date %s, was %s", changed, got, date)
			}
		case <-time.After(comeOnlineWait):
			t.Fatal("the key wasn't announced")
		}
	}
}

// startupAccount is acct, saved at cfgPath, as the daemon has it once
// started; the file must be left as it was.
func startupAccount(t *testing.T, cfgPath string, acct config.Account) config.Account {
	t.Helper()
	if err := config.WriteAccount(cfgPath, acct); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Path: cfgPath, Accounts: []config.Account{acct}}
	ensureGPGKeys(cfg)
	if after, err := os.ReadFile(cfgPath); err != nil || string(after) != string(before) {
		t.Errorf("the config became %q, %v; was %q", after, err, before)
	}
	return cfg.Accounts[0]
}

// TestUnresolvedKeyNotAnnounced: a gpg_key_id that names no key of ours is
// kept, and announced to no one.
func TestUnresolvedKeyNotAnnounced(t *testing.T) {
	newTestKeyring(t)
	for _, uid := range []string{"One <me@one.test>", "Two <me@two.test>"} {
		genOpenPGPKey(t, uid)
	}
	for name, id := range map[string]string{"unknown": bogusOwnID, "several": "me@"} {
		t.Run(name, func(t *testing.T) {
			o := newOnlineAccount(t)
			keys := &ownKeysNode{}
			o.srv.answer = keys.answer
			o.account.GPGKeyID = id
			o.account = startupAccount(t, o.a.cfgPath, o.account)
			if o.account.GPGKeyID != id {
				t.Errorf("gpg_key_id became %q", o.account.GPGKeyID)
			}
			o.start(t)
			o.awaitOnline(t)
			s, _ := o.a.session(0)
			publishOwnGPGKey(context.Background(), s)
			if published, announced := keys.state(); published != nil || announced != nil {
				t.Errorf("published %v and announced %v", published, announced)
			}
		})
	}
}

// TestDefaultKeySavedByFingerprint: gpg.conf's default-key, a key id, is
// saved for an account without a key as the key's fingerprint.
func TestDefaultKeySavedByFingerprint(t *testing.T) {
	newTestKeyring(t)
	fpr := genOpenPGPKey(t, "xmpp:"+fakeUser)
	if err := os.WriteFile(filepath.Join(os.Getenv("GNUPGHOME"), "gpg.conf"), []byte("default-key "+fpr[24:]+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	acct := config.Account{JID: fakeUser, Password: "pw"}
	if err := config.WriteAccount(cfgPath, acct); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Path: cfgPath, Accounts: []config.Account{acct}}
	ensureGPGKeys(cfg)
	if got := cfg.Accounts[0].GPGKeyID; got != fpr {
		t.Errorf("the account's key is %q, want %q", got, fpr)
	}
	assertSavedKey(t, cfgPath, fpr)
}

func assertSavedKey(t *testing.T, cfgPath, fpr string) {
	t.Helper()
	saved, err := os.ReadFile(cfgPath)
	if err != nil || !regexp.MustCompile(`gpg_key_id = ["']`+fpr+`["']`).Match(saved) {
		t.Errorf("the config is %q, %v; want the key %s", saved, err, fpr)
	}
}

// TestAddedAccountsKey: the key typed when adding an account is saved by its
// fingerprint, and one that isn't there is refused before anything is done.
func TestAddedAccountsKey(t *testing.T) {
	newTestKeyring(t)
	fpr := genOpenPGPKey(t, "xmpp:"+fakeUser)
	keyring.MockInit()

	t.Run("found", func(t *testing.T) {
		o := newOnlineAccount(t)
		o.a.useGPG, o.a.queries, o.a.sessions = true, o.db, nil
		if _, err := o.a.AddAccount(fakeUser, "pw", fpr[24:], false); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := o.a.RemoveAccount(0); err != nil {
				t.Error(err)
			}
		})
		assertSavedKey(t, o.a.cfgPath, fpr)
	})
	t.Run("not found", func(t *testing.T) {
		o := newOnlineAccount(t)
		o.a.useGPG, o.a.queries, o.a.sessions = true, o.db, nil
		_, err := o.a.AddAccount(fakeUser, "pw", bogusOwnID, true)
		if err == nil || !strings.Contains(err.Error(), bogusOwnID) {
			t.Errorf("adding it: %v, want the key refused", err)
		}
		if there, err := config.AccountExists(o.a.cfgPath, fakeUser); err != nil || there {
			t.Errorf("in the config: %v, %v", there, err)
		}
	})
}
