package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jim-ww/kage/call"
	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/xmpp"
	"github.com/pion/webrtc/v4"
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

// relayOnly is whether connections to peer go through a relay only, so they
// don't learn our address.
func (s *accountSession) relayOnly(peer string) bool {
	switch relay, _ := callRelay.Load().(config.Relay); relay {
	case config.RelayAll:
		return true
	case config.RelayStrangers:
		return !s.isContact(bareJID(peer))
	}
	return false
}

// relayServersOf is iceServersOf's TURN servers, errNoRelay if there are
// none.
func relayServersOf(ctx context.Context, client *xmpp.Client, what, sid string) ([]webrtc.ICEServer, error) {
	servers := slices.DeleteFunc(iceServersOf(ctx, client, what, sid), func(s webrtc.ICEServer) bool {
		return !slices.ContainsFunc(s.URLs, func(u string) bool {
			scheme, _, _ := strings.Cut(strings.ToLower(u), ":")
			return scheme == "turn" || scheme == "turns"
		})
	})
	if len(servers) == 0 {
		return nil, errNoRelay
	}
	return servers, nil
}

// checkRelay is why the call can't be made or answered, if it has to go
// through a relay and there's none.
func (c *callSession) checkRelay(ctx context.Context) error {
	if !c.sess.relayOnly(c.peer) {
		return nil
	}
	_, err := relayServersOf(ctx, c.conn(), "call", c.sid)
	return err
}

// newPeerConnection is the call's connection, through a relay only if its
// peer isn't to learn our address.
func (c *callSession) newPeerConnection(ctx context.Context) (*call.PeerConnection, error) {
	if !c.sess.relayOnly(c.peer) {
		return call.NewPeerConnection(iceServersOf(ctx, c.client, "call", c.sid), c.sess.callCertificate(ctx))
	}
	servers, err := relayServersOf(ctx, c.conn(), "call", c.sid)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.relayed = true
	c.mu.Unlock()
	return call.NewRelayedPeerConnection(servers, c.sess.callCertificate(ctx))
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
