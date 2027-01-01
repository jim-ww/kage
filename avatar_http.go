package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/jim-ww/kage/publichttp"
	"github.com/jim-ww/kage/socks"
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

// fetchHTTPAvatar is the avatar at link (XEP-0084 §4.2.1), at most
// xmpp.AvatarMaxBytes of it, through via. Only public addresses are reached:
// the URL comes from someone else.
func fetchHTTPAvatar(ctx context.Context, via *socks.Proxy, link string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}
	if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
		return nil, fmt.Errorf("avatar at a %q URL", req.URL.Scheme)
	}
	web := publichttp.NewClientVia(via, httpAvatarTimeout)
	defer web.CloseIdleConnections()
	resp, err := web.Do(req)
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
