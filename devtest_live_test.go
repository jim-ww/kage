//go:build integration

package main

import (
	"crypto/tls"
	"crypto/x509"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"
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
