package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/jim-ww/kage/call"
	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/socks"
	"github.com/jim-ww/kage/xmpp"
	"github.com/pion/stun/v4"
	"github.com/pion/webrtc/v4"
	"golang.org/x/net/proxy"
)

// iceDiscoveryTimeout bounds asking the account's server for its STUN/TURN
// services as a call or a file's connection is set up; one without them
// still tries every other route.
const iceDiscoveryTimeout = 5 * time.Second

// callRelay mirrors cfg.Relay (a config.Relay) - same reasoning as
// notifyEnabled.
var callRelay atomic.Value

// errNoRelay is why nothing connects to someone who isn't to learn our
// address: only a TURN server hides it.
var errNoRelay = errors.New("no relay to hide your IP address (calls.relay): neither your server nor config.toml has a TURN server")

// errNoProxiedRelay is errNoRelay for an account behind a proxy.
var errNoProxiedRelay = errors.New("no relay that can be reached through the account's proxy: neither your server nor config.toml has a TURN server over TCP")

// relayOnly is whether connections to peer go through a relay only, so they
// don't learn our address. Those of an account behind a proxy all do.
func (s *accountSession) relayOnly(peer string) bool {
	if s.proxy() != nil {
		return true
	}
	switch relay, _ := callRelay.Load().(config.Relay); relay {
	case config.RelayAll:
		return true
	case config.RelayStrangers:
		return !s.isContact(bareJID(peer))
	}
	return false
}

// icePath is how a peer connection finds its way to the other side.
type icePath struct {
	servers []webrtc.ICEServer
	// relayed is whether it goes through the servers' TURN ones only.
	relayed bool
	// dialer connects to them, through the account's proxy; nil for
	// directly.
	dialer proxy.Dialer
}

// icePathTo is the path of session sid, a call or a file's (what), to peer;
// an error if only a relay will do and there's none. An account behind a
// proxy reaches nothing but TURN servers over TCP: a SOCKS5 proxy, Tor's at
// least, carries nothing else.
func (s *accountSession) icePathTo(ctx context.Context, client *xmpp.Client, peer, what, sid string) (icePath, error) {
	if !s.relayOnly(peer) {
		return icePath{servers: iceServersOf(ctx, client, what, sid)}, nil
	}
	via := s.proxy() // the one all of it goes by
	path := icePath{relayed: true}
	overTLS := map[string]bool{}
	for _, server := range iceServersOf(ctx, client, what, sid) {
		server.URLs = slices.DeleteFunc(server.URLs, func(u string) bool {
			uri, err := stun.ParseURI(u)
			if err != nil || uri.Scheme != stun.SchemeTypeTURN && uri.Scheme != stun.SchemeTypeTURNS {
				return true
			}
			if uri.Scheme == stun.SchemeTypeTURNS {
				overTLS[net.JoinHostPort(uri.Host, strconv.Itoa(uri.Port))] = true
			}
			return via != nil && uri.Proto != stun.ProtoTypeTCP
		})
		if len(server.URLs) > 0 {
			path.servers = append(path.servers, server)
		}
	}
	switch {
	case via == nil && len(path.servers) == 0:
		return icePath{}, errNoRelay
	case via != nil && len(path.servers) == 0:
		return icePath{}, errNoProxiedRelay
	case via != nil:
		path.dialer = socks.RelayDialer{Proxy: via, OverTLS: overTLS}
	}
	return path, nil
}

// checkRelay is why the call can't be made or answered, if it has to go
// through a relay and there's none.
func (c *callSession) checkRelay(ctx context.Context) error {
	if !c.sess.relayOnly(c.peer) {
		return nil
	}
	_, err := c.sess.icePathTo(ctx, c.conn(), c.peer, "call", c.sid)
	return err
}

// newPeerConnection is the call's connection, through a relay only if its
// peer isn't to learn our address.
func (c *callSession) newPeerConnection(ctx context.Context) (*call.PeerConnection, error) {
	path, err := c.sess.icePathTo(ctx, c.conn(), c.peer, "call", c.sid)
	if err != nil {
		return nil, err
	}
	if !path.relayed {
		return call.NewPeerConnection(path.servers, c.sess.callCertificate(ctx))
	}
	c.mu.Lock()
	c.relayed = true
	c.mu.Unlock()
	return call.NewRelayedPeerConnection(path.servers, c.sess.callCertificate(ctx), path.dialer)
}

// listICEServices asks client's server for its STUN/TURN services.
// Swapped out by tests.
var listICEServices = func(ctx context.Context, client *xmpp.Client) ([]xmpp.ExternalService, error) {
	return client.ICEServices(ctx)
}

// iceServersOf is what a peer connection of session sid, a call or a
// file's (what), gathers its candidates through: the servers config.toml
// names, then the STUN/TURN services client's server offers (XEP-0215).
// Asked per session, since a TURN service's credentials expire.
func iceServersOf(ctx context.Context, client *xmpp.Client, what, sid string) []webrtc.ICEServer {
	servers := iceServersFromConfig(configuredICEServers())
	ctx, cancel := context.WithTimeout(ctx, iceDiscoveryTimeout)
	defer cancel()
	svcs, err := listICEServices(ctx, client)
	if err != nil {
		slog.Info(what+": no STUN/TURN services from the server", "sid", sid, "err", err)
	}
	servers = append(servers, iceServersFromServices(svcs)...)
	if len(servers) == 0 {
		slog.Warn(what+": no STUN/TURN servers, offering only this host's addresses", "sid", sid)
	}
	return servers
}

// iceServersFromConfig is config.toml's ice_servers as pion takes them,
// their password_cmds run now; one whose command fails is left out.
func iceServersFromConfig(servers []config.ICEServer) []webrtc.ICEServer {
	out := make([]webrtc.ICEServer, 0, len(servers))
	for _, s := range servers {
		password, err := s.ResolvePassword()
		if err != nil {
			slog.Warn("leaving out an ICE server", "url", s.URL, "err", err)
			continue
		}
		out = append(out, iceServer(s.URL, s.Username, password))
	}
	return out
}

// iceServersFromServices is the server's XEP-0215 services as pion takes
// them: a STUN/TURN URI (RFC 7064/7065) each.
func iceServersFromServices(svcs []xmpp.ExternalService) []webrtc.ICEServer {
	out := make([]webrtc.ICEServer, 0, len(svcs))
	for _, s := range svcs {
		addr := s.Host
		if s.Port > 0 {
			addr = net.JoinHostPort(s.Host, strconv.Itoa(s.Port))
		} else if ip := net.ParseIP(s.Host); ip != nil && ip.To4() == nil {
			addr = "[" + s.Host + "]"
		}
		url := s.Type + ":" + addr
		// A STUN URI takes no transport (RFC 7064).
		if (s.Type == "turn" || s.Type == "turns") && s.Transport != "" {
			url += "?transport=" + s.Transport
		}
		out = append(out, iceServer(url, s.Username, s.Password))
	}
	return out
}

func iceServer(url, username, password string) webrtc.ICEServer {
	s := webrtc.ICEServer{URLs: []string{url}, Username: username}
	if password != "" {
		s.Credential = password
	}
	return s
}
