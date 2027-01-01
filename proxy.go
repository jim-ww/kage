package main

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/ipc"
	"github.com/jim-ww/kage/socks"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
)

// route is how an account reaches the network.
type route struct {
	via *socks.Proxy // nil for directly
	// ctx ends, and what's under way with it, once the account goes another
	// way.
	ctx  context.Context
	stop context.CancelFunc
}

// proxy is what everything of s's goes through, nil for nothing.
func (s *accountSession) proxy() *socks.Proxy {
	if r := s.route.Load(); r != nil {
		return r.via
	}
	return nil
}

// throughProxy is s's proxy, and ctx, also ended if s gets another; release
// frees it.
func (s *accountSession) throughProxy(ctx context.Context) (_ context.Context, via *socks.Proxy, release func()) {
	var r *route
	if s != nil {
		r = s.route.Load()
	}
	if r == nil {
		return ctx, nil, func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	unhook := context.AfterFunc(r.ctx, cancel)
	return ctx, r.via, func() {
		unhook()
		cancel()
	}
}

// setProxy has s go through via, ending all that went another way.
func (s *accountSession) setProxy(via *socks.Proxy) {
	r := &route{via: via}
	r.ctx, r.stop = context.WithCancel(context.Background())
	s.wish.mu.Lock() // see useClient
	was := s.route.Swap(r)
	client := s.client.Load()
	s.wish.mu.Unlock()
	if was == nil {
		return
	}
	was.stop()
	if client != nil {
		client.Kill() // superviseAccount reconnects
	}
	// Told over the new connection, if at all.
	if s.currentCall() != nil {
		go recoverAndLog(s.account.JID, "ending a call as the proxy changed", func() {
			ctx, cancel := context.WithTimeout(context.Background(), shutdownHangupTimeout)
			defer cancel()
			if err := s.hangupCall(ctx); err != nil {
				slog.Info("hanging up as the proxy changed", "jid", s.account.JID, "err", err)
			}
		})
	}
	s.transfers.Range(func(_, t any) bool {
		go t.(*fileTransfer).failWith(xmpp.ReasonConnectivityError, "the account's proxy changed")
		return true
	})
}

// proxyCheckInterval is how often config.toml is looked at for another proxy.
const proxyCheckInterval = time.Second

// followProxies keeps every account behind the proxy config.toml has for it,
// as it's changed: one set while the daemon runs must not wait for the next
// start, everything going around it until then.
func (a *adapter) followProxies(ctx context.Context) {
	var cfg config.Config
	var seen os.FileInfo
	known := false // cfg was read
	for {
		info, err := os.Stat(a.cfgPath)
		if err == nil && (seen == nil || !os.SameFile(info, seen) || !info.ModTime().Equal(seen.ModTime()) || info.Size() != seen.Size()) {
			seen = info
			if read, err := config.Load(a.cfgPath); err != nil {
				slog.Warn("config.toml changed, and can't be read", "err", err)
				broadcast(a.srv, ui.NoticeMsg{Text: "config.toml can't be read, its last settings stay: " + err.Error()})
			} else {
				if known && read.Proxy != cfg.Proxy {
					a.cancelSignUps()
				}
				cfg, known = read, true
			}
		}
		// Each time: an account may have been added since, by what it said
		// before.
		if known {
			a.applyProxies(cfg)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(proxyCheckInterval):
		}
	}
}

// applyProxies moves the accounts whose proxy isn't cfg's over to it.
func (a *adapter) applyProxies(cfg config.Config) {
	a.mu.Lock()
	sessions := append([]*accountSession(nil), a.sessions...)
	a.mu.Unlock()
	for i, s := range sessions {
		if s == nil {
			continue
		}
		setting := cfg.Proxy
		for _, acct := range cfg.Accounts {
			if acct.JID == s.account.JID {
				setting = acct.Proxy
			}
		}
		via, err := socks.Parse(setting)
		if err != nil {
			continue // not once loaded
		}
		via = via.Isolated(s.account.JID)
		if via.String() == s.proxy().String() {
			continue
		}
		slog.Info("the account's proxy changed, reconnecting", "jid", s.account.JID, "proxied", via != nil)
		s.setProxy(via)
		broadcast(a.srv, ui.AccountProxyMsg{AccountIdx: i, Proxy: via.String()})
	}
}

// cancelSignUps ends every registration under way.
func (a *adapter) cancelSignUps() {
	a.signupsMu.Lock()
	clients := make([]ipc.ClientID, 0, len(a.signups))
	for client := range a.signups {
		clients = append(clients, client)
	}
	a.signupsMu.Unlock()
	for _, client := range clients {
		a.CancelSignUp(client)
	}
}
