//go:build !windows

package ipc

import (
	"net"
	"os"
	"testing"
)

// TestSocketOnlyForItsUser checks nobody else can connect to the socket, a
// new one or one replacing what a killed daemon left.
func TestSocketOnlyForItsUser(t *testing.T) {
	sock := testSocket(t)
	for _, when := range []string{"new", "replacing a stale one"} {
		ln, err := Listen(sock)
		if err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		info, err := os.Stat(sock)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Errorf("%s: mode %o, want 600", when, got)
		}
		ln.(*net.UnixListener).SetUnlinkOnClose(false)
		ln.Close()
	}
}
