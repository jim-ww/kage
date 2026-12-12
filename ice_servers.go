package main

import (
	"context"
	"log/slog"
	"net"
	"strconv"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/xmpp"
	"github.com/pion/webrtc/v4"
)

// iceDiscoveryTimeout bounds asking the account's server for its STUN/TURN
// services as a call or a file's connection is set up; one without them
// still tries every other route.
const iceDiscoveryTimeout = 5 * time.Second

// iceServers is what a call gathers its candidates through (see
// iceServersOf).
func (c *callSession) iceServers(ctx context.Context) []webrtc.ICEServer {
	return iceServersOf(ctx, c.client, "call", c.sid)
}

// iceServersOf is what a peer connection of session sid, a call or a
// file's (what), gathers its candidates through: the servers config.toml
// names, then the STUN/TURN services client's server offers (XEP-0215).
// Asked per session, since a TURN service's credentials expire.
func iceServersOf(ctx context.Context, client *xmpp.Client, what, sid string) []webrtc.ICEServer {
	servers := iceServersFromConfig(configuredICEServers())
	ctx, cancel := context.WithTimeout(ctx, iceDiscoveryTimeout)
	defer cancel()
	svcs, err := client.ICEServices(ctx)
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
