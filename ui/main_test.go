package ui

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"testing"

	"github.com/jim-ww/kage/publichttp"
	"github.com/jim-ww/kage/socks"
)

// TestMain keeps every test's attachment cache in a temporary dir, and
// attachment fetches off the network: only a loopback httptest server is
// reachable. Link previews are off unless a
// test turns them on, and limited to public addresses anyway. The clipboard
// is empty.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "kage-ui-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	AttachmentsDir = dir
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	dial := transport.DialContext
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, _ := net.SplitHostPort(addr)
		if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
			return nil, fmt.Errorf("test dialed %s: only loopback is allowed", addr)
		}
		return dial(ctx, network, addr)
	}
	askedFetchClient = &http.Client{Transport: transport}
	autoFetchClient = func(*socks.Proxy, []string) *http.Client { return askedFetchClient }
	// Link previews refuse loopback outside tests.
	publichttp.AllowLoopback(true)
	// Pasting and copying pictures never touch the user's real clipboard.
	readClipboardImageFn = func() ([]byte, error) { return nil, errNoImage }
	readClipboardText = func() (string, error) { return "", nil }
	writeClipboardImageFn = func([]byte, string) error { return errors.New("no clipboard in tests") }
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// setAttachmentsDir has attachments cached in dir, "" for the default place,
// for the duration of t.
func setAttachmentsDir(t testing.TB, dir string) {
	t.Helper()
	old := AttachmentsDir
	AttachmentsDir = dir
	t.Cleanup(func() { AttachmentsDir = old })
}
