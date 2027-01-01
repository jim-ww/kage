//go:build integration

package xmpp

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"
)

// devtestTLSConfig loads the local Prosody test instance's self-signed cert
// (see devtest/prosody/README.md), skipping the test if it hasn't been set
// up or isn't currently running. Mirrors the same-named helper in the root
// package's devtest_live_test.go.
func devtestTLSConfig(t *testing.T) *tls.Config {
	t.Helper()
	certPEM, err := os.ReadFile("../devtest/prosody/certs/localhost.crt")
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
// `go test ./...` runs packages at once, and live tests that share an
// account (see newAccount) would see each other's roster, avatar or archive
// changes land mid-test. Held per process, as tests within one run one at a
// time.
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

// testAccount is an account on the devtest server.
type testAccount struct{ jid, pw string }

// newAccount registers a throwaway account, deleted once the test ends. A
// test never logs in as the shared alice and bob: it would start from
// whatever roster, PEP nodes and archive earlier runs left them, and their
// archives grow every run until the server is slow to answer them.
func newAccount(t *testing.T) testAccount {
	t.Helper()
	tlsConfig := devtestTLSConfig(t)
	var b [8]byte
	_, _ = rand.Read(b[:])
	name := hex.EncodeToString(b[:])
	a := testAccount{jid: "kagetest-" + name + "@localhost", pw: "pw-" + name}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := Register(ctx, a.jid, a.pw, tlsConfig, nil, nil); err != nil {
		t.Skipf("devtest prosody would not register %s (run setup.sh after a template change): %v", a.jid, err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		c, err := Dial(ctx, a.jid, a.pw, tlsConfig)
		if err != nil {
			return // deleted by the test itself
		}
		if err := c.CancelRegistration(ctx); err != nil {
			t.Logf("deleting throwaway account %s: %v", a.jid, err)
		}
		c.Close()
	})
	return a
}
