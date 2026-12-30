package main

import (
	"cmp"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/ipc"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
)

func TestHasXMPPUserID(t *testing.T) {
	uids := []string{"Juliet <juliet@example.org>", "xmpp:Juliet@Example.ORG"}
	if !hasXMPPUserID(uids, "juliet@example.org/balcony") {
		t.Error("a User ID with the address differently cased wasn't found")
	}
	if hasXMPPUserID(uids, "romeo@example.org") || hasXMPPUserID([]string{"juliet@example.org"}, "juliet@example.org") {
		t.Error("a User ID without the xmpp: address was taken for it")
	}
}

// newTestKeyring has gpg use a keyring of the test's own.
func newTestKeyring(t *testing.T) {
	t.Helper()
	t.Setenv("GNUPGHOME", t.TempDir())
	t.Cleanup(func() { exec.Command("gpgconf", "--kill", "gpg-agent").Run() })
}

// genOpenPGPKey generates a key with User ID uid in the keyring at
// GNUPGHOME, returning its fingerprint.
func genOpenPGPKey(t *testing.T, uid string) string {
	t.Helper()
	if out, err := exec.Command("gpg", "--batch", "--passphrase", "", "--quick-gen-key", uid, "future-default", "default", "never").CombinedOutput(); err != nil {
		t.Fatalf("gpg --quick-gen-key: %v\n%s", err, out)
	}
	return keyFingerprint(t, uid)
}

// keyFingerprint is the fingerprint of the key with User ID uid in the
// keyring at GNUPGHOME.
func keyFingerprint(t *testing.T, uid string) string {
	t.Helper()
	out, err := exec.Command("gpg", "--batch", "--list-keys", "--with-colons", uid).Output()
	if err != nil {
		t.Fatalf("gpg --list-keys: %v", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if f := strings.Split(line, ":"); len(f) > 9 && f[0] == "fpr" {
			return f[9]
		}
	}
	t.Fatalf("no key with User ID %s", uid)
	return ""
}

const (
	pgpMe  = "me@example.com"
	pgpBob = "bob@example.com"
	// comparedKey is a key of bob's the user may have verified; nothing is
	// signed with it, so it's in no keyring.
	comparedKey = "00000000000000000000000000000000000000C0"
)

// openPGPSignerSession is a session of pgpMe, offline, that knows bobKey
// and comparedKey as bob's.
func openPGPSignerSession(t *testing.T, bobKey string) *accountSession {
	t.Helper()
	_, q, err := storage.Open(filepath.Join(t.TempDir(), "kage.db"))
	if err != nil {
		t.Fatal(err)
	}
	s := &accountSession{account: config.Account{JID: pgpMe}, db: q, useGPG: true}
	for _, key := range []string{bobKey, comparedKey} {
		announceTestKey(t, s, pgpBob, key, openPGPUndecided)
	}
	return s
}

// announceTestKey records key as announced by jid, trusted as trust.
func announceTestKey(t *testing.T, s *accountSession, jid, key, trust string) {
	t.Helper()
	ctx := context.Background()
	if err := s.db.AnnounceOpenPGPKey(ctx, storage.AnnounceOpenPGPKeyParams{AccountJid: pgpMe, Jid: jid, Fingerprint: key}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.SetOpenPGPKeyTrust(ctx, storage.SetOpenPGPKeyTrustParams{AccountJid: pgpMe, Jid: jid, Fingerprint: key, Trust: trust}); err != nil {
		t.Fatal(err)
	}
}

// spacedFingerprint is fpr as gpg --fingerprint shows it.
func spacedFingerprint(fpr string) string {
	var groups []string
	for g := range slices.Chunk([]byte(fpr), 4) {
		groups = append(groups, string(g))
	}
	return strings.Join(groups[:5], " ") + "  " + strings.Join(groups[5:], " ")
}

// TestCheckOpenPGPSigner checks which signers are taken for the sender
// (XEP-0373 §3.2), and which of them the user still has to decide on.
func TestCheckOpenPGPSigner(t *testing.T) {
	newTestKeyring(t)
	bobKey, myKey := genOpenPGPKey(t, "xmpp:"+pgpBob), genOpenPGPKey(t, "xmpp:"+pgpMe)
	t.Cleanup(func() { omemoTrust.Store("") })
	const mark = "bob's key"
	for name, c := range map[string]struct {
		policy, trust, compared, pinned string
		want, refused                   string
	}{
		"blind":                        {policy: config.TrustBlind, compared: openPGPVerified},
		"btbv, none verified":          {policy: config.TrustBTBV},
		"btbv, another verified":       {policy: config.TrustBTBV, compared: openPGPVerified, want: mark},
		"btbv, another only trusted":   {policy: config.TrustBTBV, compared: openPGPTrusted},
		"btbv, another pinned":         {policy: config.TrustBTBV, pinned: comparedKey, want: mark},
		"manual":                       {policy: config.TrustManual, want: mark},
		"manual, trusted":              {policy: config.TrustManual, trust: openPGPTrusted},
		"manual, verified":             {policy: config.TrustManual, trust: openPGPVerified},
		"manual, pinned":               {policy: config.TrustManual, pinned: strings.ToLower(bobKey)},
		"pinned, spaced":               {policy: config.TrustManual, pinned: spacedFingerprint(bobKey)},
		"pinned, 0x":                   {policy: config.TrustManual, pinned: "0x" + bobKey},
		"pinned by long id":            {policy: config.TrustManual, pinned: bobKey[24:]},
		"pinned by long id, another":   {policy: config.TrustBTBV, pinned: comparedKey[24:], want: mark},
		"pinned by short id":           {policy: config.TrustManual, pinned: bobKey[32:], want: mark},
		"pinned by address":            {policy: config.TrustManual, pinned: pgpBob, want: mark},
		"blocked, whatever the policy": {policy: config.TrustBlind, trust: openPGPBlocked, refused: "you blocked"},
	} {
		t.Run(name, func(t *testing.T) {
			omemoTrust.Store(c.policy)
			s := openPGPSignerSession(t, bobKey)
			announceTestKey(t, s, pgpBob, bobKey, c.trust)
			announceTestKey(t, s, pgpBob, comparedKey, c.compared)
			if c.pinned != "" {
				s.account.GPGPeers = map[string]string{pgpBob: c.pinned}
			}
			if c.pinned != "" && c.pinned != comparedKey && c.pinned != comparedKey[24:] {
				if _, err := s.gpg.SignEncrypt([]byte("hi"), myKey, []string{c.pinned}); err != nil {
					t.Errorf("encrypting to the pinned key: %v", err)
				}
			}
			untrusted, err := checkOpenPGPSigner(context.Background(), s, pgpBob, bobKey)
			if c.refused != "" {
				if err == nil || !strings.Contains(err.Error(), c.refused) {
					t.Fatalf("err = %v, want one with %q", err, c.refused)
				}
				return
			}
			want := ""
			if c.want != "" {
				want = untrustedOpenPGPKey(pgpBob, bobKey)
			}
			if err != nil || untrusted != want {
				t.Fatalf("untrusted %q, %v, want %q", untrusted, err, want)
			}
		})
	}

	for name, c := range map[string]struct {
		policy, chosen, trust string
		marked                bool
	}{
		"ours, the one chosen":         {policy: config.TrustManual, chosen: strings.ToLower(myKey)},
		"ours, another":                {policy: config.TrustBTBV, chosen: comparedKey, marked: true},
		"ours, another trusted":        {policy: config.TrustBTBV, chosen: comparedKey, trust: openPGPTrusted},
		"ours, another, blind":         {policy: config.TrustBlind, chosen: comparedKey},
		"ours, with none chosen":       {policy: config.TrustBTBV},
		"ours, none chosen, by manual": {policy: config.TrustManual, marked: true},
	} {
		t.Run(name, func(t *testing.T) {
			omemoTrust.Store(c.policy)
			s := openPGPSignerSession(t, bobKey)
			s.account.GPGKeyID = c.chosen
			announceTestKey(t, s, pgpMe, myKey, cmp.Or(c.trust, openPGPUndecided))
			want := ""
			if c.marked {
				want = untrustedOpenPGPKey(pgpMe, myKey)
			}
			if untrusted, err := checkOpenPGPSigner(context.Background(), s, pgpMe, myKey); untrusted != want || err != nil {
				t.Fatalf("untrusted %q, %v, want %q", untrusted, err, want)
			}
		})
	}
}

// TestOwnOtherOpenPGPKey: what another client of ours signs with a key of its
// own is marked until the user trusts that key, on a list without the one
// they chose, which needs no trust to be written to.
func TestOwnOtherOpenPGPKey(t *testing.T) {
	newTestKeyring(t)
	bobKey, chosen, other := genOpenPGPKey(t, "xmpp:"+pgpBob), genOpenPGPKey(t, "xmpp:"+pgpMe), genOpenPGPKey(t, "my phone")
	runGPG(t, "--quick-add-uid", other, "xmpp:"+pgpMe)
	t.Cleanup(func() { omemoTrust.Store("") })
	omemoTrust.Store(config.TrustBTBV)
	ctx := context.Background()
	s := openPGPSignerSession(t, bobKey)
	s.account.GPGKeyID = chosen
	announceTestKey(t, s, pgpMe, chosen, openPGPUndecided)
	announceTestKey(t, s, pgpMe, other, openPGPUndecided)
	a := &adapter{sessions: []*accountSession{s}, useGPG: true}

	sealed, err := xmpp.SealSigncrypt(xmpp.EnvelopeContent{Body: "from my phone"}, pgpBob)
	if err != nil {
		t.Fatal(err)
	}
	ct, err := s.gpg.SignEncrypt(sealed, other, []string{bobKey, chosen})
	if err != nil {
		t.Fatal(err)
	}
	s.processMAMItem(ctx, nil, 0, pgpBob, pgpMe, "bob", xmpp.ArchivedMessage{
		ArchiveID: "a1", ID: "m1", From: pgpMe + "/phone", To: pgpBob, OpenPGP: ct, SentAt: time.Now(),
	}, &mamWalk{})

	check := func(when, mark string, trust ui.DeviceTrust, noteTo []string, awaiting int) {
		t.Helper()
		hist := loadHistory(ctx, s, pgpBob, "bob")
		if len(hist) != 1 || hist[0].Content != "from my phone" || !hist[0].IsMe || hist[0].UntrustedKey != mark {
			t.Errorf("%s: stored %+v, want it marked %q", when, hist, mark)
		}
		list, err := a.PeerOpenPGPKeys(0, pgpMe)
		if want := []ui.OpenPGPKey{{Fingerprint: other, Announced: true, Trust: trust}}; err != nil || !slices.Equal(list.Keys, want) {
			t.Errorf("%s: listed %+v, %v, want %+v", when, list.Keys, err, want)
		}
		keys, left, err := openPGPRecipients(ctx, s, pgpMe)
		if err != nil || !slices.Equal(keys, noteTo) || left != awaiting {
			t.Errorf("%s: a note to self goes to %q, %d awaiting, %v; want %q, %d", when, keys, left, err, noteTo, awaiting)
		}
	}
	check("received", untrustedOpenPGPKey(pgpMe, other), ui.DeviceUndecided, []string{chosen}, 1)
	if err := a.SetOpenPGPKeyTrust(0, pgpMe, other, ui.DeviceVerified); err != nil {
		t.Fatal(err)
	}
	check("verified", "", ui.DeviceVerified, []string{chosen, other}, 0)
}

// TestOpenPGPUntrustedSignerMarked checks a message signed by a key waiting
// for the user's trust is marked however it comes, until they trust it.
func TestOpenPGPUntrustedSignerMarked(t *testing.T) {
	newTestKeyring(t)
	bobKey, myKey := genOpenPGPKey(t, "xmpp:"+pgpBob), genOpenPGPKey(t, "xmpp:"+pgpMe)
	t.Cleanup(func() { omemoTrust.Store("") })
	omemoTrust.Store(config.TrustManual)
	ctx := context.Background()
	mark := untrustedOpenPGPKey(pgpBob, bobKey)

	type fixture struct {
		a      *adapter
		s      *accountSession
		srv    *ipc.Server
		events chan any
	}
	seal := func(t *testing.T, s *accountSession, content xmpp.EnvelopeContent) []byte {
		t.Helper()
		sealed, err := xmpp.SealSigncrypt(content, pgpMe)
		if err != nil {
			t.Fatal(err)
		}
		ct, err := s.gpg.SignEncrypt(sealed, bobKey, []string{myKey})
		if err != nil {
			t.Fatal(err)
		}
		return ct
	}
	live := func(t *testing.T, f fixture, id string, content xmpp.EnvelopeContent) {
		handleIncomingMessage(ctx, f.srv, 0, f.s, xmpp.MessageEvent{
			ID: id, From: pgpBob + "/pc", To: pgpMe, OpenPGP: seal(t, f.s, content), SentAt: time.Now(),
		})
	}

	for name, c := range map[string]struct {
		receive func(t *testing.T, f fixture)
		// announced is the key the event telling the TUIs names, if it's the
		// one this way of receiving sends.
		announced func(ev any) (key string, ok bool)
	}{
		"live": {
			receive: func(t *testing.T, f fixture) { live(t, f, "m1", xmpp.EnvelopeContent{Body: "hello"}) },
			announced: func(ev any) (string, bool) {
				m, ok := ev.(ui.IncomingMessageMsg)
				return m.Message.UntrustedKey, ok
			},
		},
		"correction": {
			receive: func(t *testing.T, f fixture) {
				handleIncomingMessage(ctx, f.srv, 0, f.s, xmpp.MessageEvent{ID: "m1", From: pgpBob + "/pc", To: pgpMe, Body: "helo", SentAt: time.Now()})
				live(t, f, "m2", xmpp.EnvelopeContent{Body: "hello", ReplaceID: "m1"})
			},
			announced: func(ev any) (string, bool) {
				m, ok := ev.(ui.MessageCorrectedMsg)
				return m.UntrustedKey, ok
			},
		},
		"archive": {
			receive: func(t *testing.T, f fixture) {
				f.s.processMAMItem(ctx, f.srv, 0, pgpBob, pgpMe, "bob", xmpp.ArchivedMessage{
					ArchiveID: "a1", ID: "m1", From: pgpBob + "/pc", To: pgpMe,
					OpenPGP: seal(t, f.s, xmpp.EnvelopeContent{Body: "hello"}), SentAt: time.Now(),
				}, &mamWalk{})
			},
		},
		"after unlocking our key": {
			receive: func(t *testing.T, f fixture) {
				handleIncomingMessage(ctx, f.srv, 0, f.s, xmpp.MessageEvent{ID: "m1", From: pgpBob + "/pc", To: pgpMe, Body: openPGPLockedBody, SentAt: time.Now()})
				f.s.gpgPending.add(gpgPendingMsg{
					storeID: loadHistory(ctx, f.s, pgpBob, "bob")[0].StoreID, from: pgpBob,
					msg: openPGPMessage{data: seal(t, f.s, xmpp.EnvelopeContent{Body: "hello"}), from: pgpBob + "/pc", to: pgpMe, sentAt: time.Now()},
				}, time.Now())
				if err := f.a.RetryGPGDecrypt(0); err != nil {
					t.Fatal(err)
				}
			},
			announced: func(ev any) (string, bool) {
				m, ok := ev.(ui.MessageDecryptedMsg)
				return m.UntrustedKey, ok
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			srv, events := attachedClient(t)
			s := openPGPSignerSession(t, bobKey)
			s.account.GPGKeyID = myKey
			f := fixture{a: &adapter{sessions: []*accountSession{s}, srv: srv, useGPG: true}, s: s, srv: srv, events: events}
			await := func(what string, find func(ev any) (string, bool)) {
				t.Helper()
				timeout := time.After(5 * time.Second)
				for {
					select {
					case ev := <-events:
						key, ok := find(ev)
						if !ok {
							continue
						}
						if key != mark {
							t.Errorf("%s names key %q, want %q", what, key, mark)
						}
						return
					case <-timeout:
						t.Fatalf("no event: %s", what)
					}
				}
			}
			stored := func(when, want string) {
				t.Helper()
				hist := loadHistory(ctx, s, pgpBob, "bob")
				if len(hist) != 1 || hist[0].Content != "hello" || hist[0].UntrustedKey != want {
					t.Fatalf("%s: stored %+v, want hello marked %q", when, hist, want)
				}
			}

			c.receive(t, f)
			stored("received", mark)
			if c.announced != nil {
				await("the message", c.announced)
			}
			if err := f.a.SetOpenPGPKeyTrust(0, pgpBob, comparedKey, ui.DeviceVerified); err != nil {
				t.Fatal(err)
			}
			stored("another key verified", mark)
			if err := f.a.SetOpenPGPKeyTrust(0, pgpBob, bobKey, ui.DeviceTrusted); err != nil {
				t.Fatal(err)
			}
			stored("its key trusted", "")
			await("the key trusted", func(ev any) (string, bool) {
				m, ok := ev.(ui.DeviceTrustChangedMsg)
				return m.TrustedKey, ok && m.TrustedKey != untrustedOpenPGPKey(pgpBob, comparedKey)
			})
		})
	}
}

// TestUnusableKeysLeftOut: a revoked or expired key among those a contact
// announces doesn't keep a message from the others; with no other, it's said
// why nothing is sent.
func TestUnusableKeysLeftOut(t *testing.T) {
	newTestKeyring(t)
	mine := genOpenPGPKey(t, "xmpp:"+pgpMe)
	good := genOpenPGPKey(t, "xmpp:"+pgpBob)
	revoked := genOpenPGPKey(t, "revoked")
	cert, err := os.ReadFile(filepath.Join(os.Getenv("GNUPGHOME"), "openpgp-revocs.d", revoked+".rev"))
	if err != nil {
		t.Fatal(err)
	}
	certFile := filepath.Join(t.TempDir(), "revocation")
	if err := os.WriteFile(certFile, []byte(strings.Replace(string(cert), ":-----BEGIN", "-----BEGIN", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	runGPG(t, "--import", certFile)
	runGPG(t, "--faked-system-time", "20250101T000000", "--quick-gen-key", "expired", "future-default", "default", "1d")
	expired := keyFingerprint(t, "expired")

	send := func(keys ...string) ([]string, error) {
		s := openPGPSignerSession(t, keys[0])
		s.account.GPGKeyID = mine
		s.markOpenPGPSynced(pgpBob)
		for _, key := range keys {
			announceTestKey(t, s, pgpBob, key, openPGPUndecided)
		}
		to, _, err := openPGPRecipients(t.Context(), s, pgpBob)
		if err != nil {
			return nil, err
		}
		_, err = sealOpenPGP(s, xmpp.EnvelopeContent{Body: "hi"}, pgpBob, to)
		return to, err
	}
	if to, err := send(revoked, expired, good); err != nil || !slices.Equal(to, []string{good}) {
		t.Errorf("encrypted to %v, %v; want %s alone", to, err, good)
	}
	if to, err := send(revoked, expired); err == nil || !strings.Contains(err.Error(), "revoked") {
		t.Errorf("encrypted to %v, %v; want it said they're revoked or expired", to, err)
	}
}
