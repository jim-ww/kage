// Package publichttp is the HTTP client for fetching what other people
// point kage at without asking the user (avatars, link previews,
// attachments): it only reaches public addresses, and hosts it's told to
// trust, so such a URL can't make kage request anything else on this
// machine or its network.
package publichttp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jim-ww/kage/socks"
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
	return checkIP(ip)
}

// checkName refuses what host says is on this machine or a private network.
func checkName(host string) error {
	if ip := net.ParseIP(host); ip != nil {
		return checkIP(ip)
	}
	name := strings.ToLower(strings.TrimSuffix(host, "."))
	if name == "localhost" && allowLoopback.Load() {
		return nil
	}
	last := name[strings.LastIndexByte(name, '.')+1:]
	// Numbers alone are an IPv4 address in some notation ("127.1", "0x7f.1").
	if last == "" || last == name || slices.Contains([]string{"localhost", "local", "internal", "lan", "home", "arpa"}, last) || last[0] >= '0' && last[0] <= '9' {
		return fmt.Errorf("%s is not a public address", host)
	}
	return nil
}

func checkIP(ip net.IP) error {
	if ip.IsLoopback() && allowLoopback.Load() {
		return nil
	}
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return fmt.Errorf("%s is not a public address", ip)
	}
	return nil
}

// NewClient is a client reaching public addresses only, with timeout
// bounding each request, redirects and body included. The trusted hosts
// (names as in a URL, any port) are dialed wherever they are: the user's
// own server may well be on their network.
func NewClient(timeout time.Duration, trusted ...string) *http.Client {
	return NewClientVia(nil, timeout, trusted...)
}

// NewClientVia is NewClient going through a proxy, if via isn't nil. The
// proxy looks names up, so only an address written in the URL and names that
// are never public are refused: what others lead to is the proxy's network,
// not ours.
func NewClientVia(via *socks.Proxy, timeout time.Duration, trusted ...string) *http.Client {
	public := &net.Dialer{Timeout: timeout, Control: Control}
	anywhere := &net.Dialer{Timeout: timeout}
	dial := public.DialContext
	isTrusted := func(host string) bool {
		return slices.ContainsFunc(trusted, func(h string) bool { return strings.EqualFold(h, host) })
	}
	if via != nil {
		dial = func(ctx context.Context, network, address string) (net.Conn, error) {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			if !isTrusted(host) {
				if err := checkName(host); err != nil {
					return nil, err
				}
			}
			return via.DialContext(ctx, network, address)
		}
	} else if len(trusted) > 0 {
		dial = func(ctx context.Context, network, address string) (net.Conn, error) {
			host, _, err := net.SplitHostPort(address)
			if err == nil && isTrusted(host) {
				return anywhere.DialContext(ctx, network, address)
			}
			return public.DialContext(ctx, network, address)
		}
	}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			// No proxy: it would be the one dialed, not the URL's host.
			Proxy:               nil,
			DialContext:         dial,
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
