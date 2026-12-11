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
// services as a call is set up; a call without them still tries every
// other route.
const iceDiscoveryTimeout = 5 * time.Second

// iceServers is what a call gathers its candidates through: the servers
// config.toml names, then the STUN/TURN services the account's server
// offers (XEP-0215). Asked per call, since a TURN service's credentials
// expire.
func (c *callSession) iceServers(ctx context.Context) []webrtc.ICEServer {
	servers := iceServersFromConfig(configuredICEServers())
	ctx, cancel := context.WithTimeout(ctx, iceDiscoveryTimeout)
	defer cancel()
	svcs, err := c.client.ICEServices(ctx)
	if err != nil {
		slog.Info("call: no STUN/TURN services from the server", "sid", c.sid, "err", err)
	}
	servers = append(servers, iceServersFromServices(svcs)...)
	if len(servers) == 0 {
		slog.Warn("call: no STUN/TURN servers, offering only this host's addresses", "sid", c.sid)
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
			slog.Warn("call: leaving out an ICE server", "url", s.URL, "err", err)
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
