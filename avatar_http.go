package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jim-ww/kage/xmpp"
)

// httpAvatarsEnabled and httpAvatarsAll mirror cfg.HTTPAvatars (not off;
// all) - same reasoning as notifyEnabled.
var (
	httpAvatarsEnabled atomic.Bool
	httpAvatarsAll     atomic.Bool
)

// mayFetchHTTPAvatar is whether bare's avatar may be fetched from where
// they host it over HTTP: fetching it tells that server our address and
// that we're online, so by http_avatars, ours and contacts' only unless
// it's "all".
func (s *accountSession) mayFetchHTTPAvatar(bare string) bool {
	if !httpAvatarsEnabled.Load() {
		return false
	}
	return httpAvatarsAll.Load() || bare == bareJID(s.account.JID) || s.isContact(bare)
}

// httpAvatarTimeout bounds fetching an avatar over HTTP, redirects and all.
const httpAvatarTimeout = 30 * time.Second

// allowLoopbackAvatars lets tests reach an httptest server; see
// publicOnlyAvatarDial.
var allowLoopbackAvatars bool

// publicOnlyAvatarDial refuses every address that isn't a public unicast
// one, checked on the address actually dialed - after DNS, and for every
// redirect - so an avatar's URL can't make kage request anything on this
// machine or its network.
func publicOnlyAvatarDial(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return fmt.Errorf("unresolved address %s", address)
	}
	if ip.IsLoopback() && allowLoopbackAvatars {
		return nil
	}
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return fmt.Errorf("%s is not a public address", ip)
	}
	return nil
}

var httpAvatarClient = &http.Client{
	Timeout: httpAvatarTimeout,
	Transport: &http.Transport{
		// No proxy: it would be the one dialed, not the avatar's host.
		Proxy:               nil,
		DialContext:         (&net.Dialer{Timeout: httpAvatarTimeout, Control: publicOnlyAvatarDial}).DialContext,
		TLSHandshakeTimeout: httpAvatarTimeout,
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

// fetchHTTPAvatar is the avatar at link (XEP-0084 §4.2.1), at most
// xmpp.AvatarMaxBytes of it.
func fetchHTTPAvatar(ctx context.Context, link string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}
	if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
		return nil, fmt.Errorf("avatar at a %q URL", req.URL.Scheme)
	}
	resp, err := httpAvatarClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("fetching avatar: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, xmpp.AvatarMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > xmpp.AvatarMaxBytes {
		return nil, fmt.Errorf("avatar over the %d byte limit", xmpp.AvatarMaxBytes)
	}
	return data, nil
}
