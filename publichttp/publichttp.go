// Package publichttp is the HTTP client for fetching what other people
// point kage at without asking the user (avatars, link previews,
// attachments): it only reaches public addresses, so such a URL can't make
// kage request anything on this machine or its network.
package publichttp

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync/atomic"
	"syscall"
	"time"
)

// allowLoopback lets tests reach an httptest server; see AllowLoopback.
var allowLoopback atomic.Bool

// AllowLoopback lets loopback addresses through, for tests.
func AllowLoopback(on bool) { allowLoopback.Store(on) }

// Control refuses every address that isn't a public unicast one. It's a
// net.Dialer's Control, so it's checked on the address actually dialed:
// after DNS, and for every redirect.
func Control(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return fmt.Errorf("unresolved address %s", address)
	}
	if ip.IsLoopback() && allowLoopback.Load() {
		return nil
	}
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return fmt.Errorf("%s is not a public address", ip)
	}
	return nil
}

// NewClient is a client reaching public addresses only, with timeout
// bounding each request, redirects and body included.
func NewClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			// No proxy: it would be the one dialed, not the URL's host.
			Proxy:               nil,
			DialContext:         (&net.Dialer{Timeout: timeout, Control: Control}).DialContext,
			TLSHandshakeTimeout: timeout,
			MaxIdleConns:        4,
			IdleConnTimeout:     30 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return fmt.Errorf("redirect to %s", req.URL.Scheme)
			}
			return nil
		},
	}
}
