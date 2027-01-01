//go:build integration

package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jim-ww/kage/xmpp"
)

// devtestTLSConfig loads the local Prosody test instance's self-signed cert,
// skipping the test if devtest/prosody hasn't been set up (see
// devtest/prosody/README.md) or its server isn't actually reachable right
// now (the cert file persists on disk even after the server's stopped, so
// checking only for the file's existence isn't enough).
func devtestTLSConfig(t *testing.T) *tls.Config {
	t.Helper()
	certPEM, err := os.ReadFile("devtest/prosody/certs/localhost.crt")
	if err != nil {
		t.Skipf("devtest/prosody not set up (run setup.sh + serve.sh): %v", err)
	}
	conn, err := net.DialTimeout("tcp", "localhost:5222", 500*time.Millisecond)
	if err != nil {
		t.Skipf("devtest/prosody not running (run serve.sh): %v", err)
	}
	conn.Close()
	lockDevtest(t)
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(certPEM)
	return &tls.Config{ServerName: "localhost", RootCAs: pool}
}

// devtestLocked is held while this process's tests use the devtest server
// (see lockDevtest): how many are, and the open lock file.
var devtestLocked struct {
	sync.Mutex
	users int
	file  *os.File
}

// lockDevtest gives the test the devtest server to itself until it ends:
// every package's live tests log in as the same alice and bob, and
// `go test ./...` runs packages at once, so one's avatar removal, roster
// change or archive sync would land in the middle of another's. Held per
// process, as tests within one run one at a time.
func lockDevtest(t *testing.T) {
	t.Helper()
	devtestLocked.Lock()
	defer devtestLocked.Unlock()
	if devtestLocked.users == 0 {
		f, err := os.OpenFile(filepath.Join(os.TempDir(), "kage-devtest-prosody.lock"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("opening devtest lock: %v", err)
		}
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
			f.Close()
			t.Fatalf("taking devtest lock: %v", err)
		}
		devtestLocked.file = f
	}
	devtestLocked.users++
	t.Cleanup(func() {
		devtestLocked.Lock()
		defer devtestLocked.Unlock()
		if devtestLocked.users--; devtestLocked.users == 0 {
			devtestLocked.file.Close() // releases the lock
			devtestLocked.file = nil
		}
	})
}

// newThrowawayAccount registers a fresh account via XEP-0077 in-band
// registration (devtest's Prosody has allow_registration and mod_register)
// and returns its bare JID and password. It's deleted from the server once
// the test ends.
//
// The shared alice/bob devtest accounts are deliberately avoided. They make
// this test both non-deterministic and hostile to its neighbours: it
// inherits whatever subscription state the previous run left (a run starting
// with the two already subscribed produces no subscription request at all
// and asserts nothing), and tearing their roster down mid-run disrupts every
// other live test using the same pair - `go test ./...` runs packages in
// parallel, so xmpp's own alice/bob tests are running at the same time. A
// pair of accounts nothing else knows about removes both problems.
func newThrowawayAccount(ctx context.Context, t *testing.T, tlsConfig *tls.Config) (jid, password string) {
	t.Helper()
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatalf("generating throwaway account name: %v", err)
	}
	name := hex.EncodeToString(b[:])
	jid, password = "kagetest-"+name+"@localhost", "pw-"+name
	if err := xmpp.Register(ctx, jid, password, tlsConfig, nil, nil); err != nil {
		t.Skipf("devtest prosody would not register %s (run setup.sh after a template change): %v", jid, err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		client, err := xmpp.Dial(ctx, jid, password, tlsConfig)
		if err != nil {
			return // deleted by the test itself
		}
		if err := client.CancelRegistration(ctx); err != nil {
			t.Logf("deleting throwaway account %s: %v", jid, err)
		}
		client.Close()
	})
	return jid, password
}

// testAccount is an account on the devtest server.
type testAccount struct{ jid, pw string }

// newAccount is newThrowawayAccount for a test that needs no context of its
// own for it.
func newAccount(t *testing.T) testAccount {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	jid, pw := newThrowawayAccount(ctx, t, devtestTLSConfig(t))
	return testAccount{jid, pw}
}

// befriend subscribes a and b to each other's presence, as contacts of long
// standing are: what PEP notifications (XEP-0163 §4.3.2) and calls without a
// propose need.
func befriend(t *testing.T, a, b testAccount) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tlsConfig := devtestTLSConfig(t)
	var clients [2]*xmpp.Client
	for i, acc := range []testAccount{a, b} {
		c, err := xmpp.Dial(ctx, acc.jid, acc.pw, tlsConfig)
		if err != nil {
			t.Fatalf("dial %s: %v", acc.jid, err)
		}
		defer c.Close()
		go func() {
			for range c.Events() {
			}
		}()
		clients[i] = c
	}
	// Each approves the other before asking (RFC 6121 §3.4), so neither
	// request waits for an answer.
	for i, peer := range []testAccount{b, a} {
		if err := clients[i].ApproveSubscription(ctx, peer.jid); err != nil {
			t.Fatal(err)
		}
	}
	for i, peer := range []testAccount{b, a} {
		if err := clients[i].AddContact(ctx, peer.jid, ""); err != nil {
			t.Fatal(err)
		}
	}
	for i, peer := range []testAccount{b, a} {
		for {
			r, err := clients[i].FetchRoster(ctx, "")
			if err != nil {
				t.Fatalf("fetching roster: %v", err)
			}
			if slices.ContainsFunc(r.Contacts, func(c xmpp.Contact) bool { return c.JID == peer.jid && c.Subscription == "both" }) {
				break
			}
			select {
			case <-ctx.Done():
				t.Fatalf("%s and %s never got subscribed to each other", a.jid, b.jid)
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
}
