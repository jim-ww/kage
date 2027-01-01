// Package socks reaches the network through an account's SOCKS5 proxy, Tor's
// say. Names are never looked up on this machine: the proxy is given them as
// they are, and what it can't look up, SRV records, is asked of public DNS
// servers through it. A nil *Proxy is no proxy: the network is used directly.
package socks

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/proxy"
)

// Proxy is a SOCKS5 proxy.
type Proxy struct {
	url    *url.URL
	dialer proxy.ContextDialer
}

// Parse is the proxy at setting, socks5://[user:password@]host:port, or nil
// if it's empty.
func Parse(setting string) (*Proxy, error) {
	if setting == "" {
		return nil, nil
	}
	// Its errors quote the URL, which may hold a password.
	u, err := url.Parse(setting)
	if err != nil || u.Hostname() == "" || u.Port() == "" || u.Scheme != "socks5" && u.Scheme != "socks5h" ||
		strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New(`a proxy is "socks5://host:port" or "socks5://user:password@host:port"`)
	}
	return newProxy(u)
}

func newProxy(u *url.URL) (*Proxy, error) {
	var auth *proxy.Auth
	if u.User != nil {
		password, _ := u.User.Password()
		auth = &proxy.Auth{User: u.User.Username(), Password: password}
		if auth.User == "" || len(auth.User) > 255 || len(password) > 255 {
			return nil, errors.New("a proxy's user name and password have at most 255 characters, the user name at least one")
		}
	}
	d, err := proxy.SOCKS5("tcp", u.Host, auth, nil)
	if err != nil {
		return nil, err
	}
	return &Proxy{url: u, dialer: d.(proxy.ContextDialer)}, nil
}

// isolation is the made-up password each name's connections are told apart
// with, new each time kage starts.
var isolation sync.Map

// Isolated is p with a user name and password made up for name, if it has
// none: Tor gives connections with different ones different circuits, so two
// accounts aren't seen coming from one address. A proxy asking for none
// ignores them.
func (p *Proxy) Isolated(name string) *Proxy {
	if p == nil || p.url.User != nil {
		return p
	}
	password, _ := isolation.LoadOrStore(name, rand.Text())
	u := *p.url
	u.User = url.UserPassword("kage", password.(string))
	isolated, err := newProxy(&u)
	if err != nil {
		panic(err) // the same address, with a user name that's fine
	}
	return isolated
}

// String is the setting Parse makes p of.
func (p *Proxy) String() string {
	if p == nil {
		return ""
	}
	return p.url.String()
}

// DialContext connects to address, over TCP only through a proxy.
func (p *Proxy) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if p == nil {
		var d net.Dialer
		return d.DialContext(ctx, network, address)
	}
	return p.dialer.DialContext(ctx, network, address)
}

// dnsTimeout bounds looking a name up through a proxy.
const dnsTimeout = 15 * time.Second

// dnsServers are asked through a proxy, over TLS, so that what's between it
// and them neither sees nor changes what's asked.
var dnsServers = []string{"9.9.9.9:853", "1.1.1.1:853"}

// dnsRoots verifies dnsServers, nil for the system's.
var dnsRoots = (*tls.Config)(nil)

// LookupSRV looks up name's SRV records for service over TCP.
func (p *Proxy) LookupSRV(ctx context.Context, service, name string) ([]*net.SRV, error) {
	if p == nil {
		_, addrs, err := net.DefaultResolver.LookupSRV(ctx, service, "tcp", name)
		return addrs, err
	}
	if !inDNS(name) {
		return nil, &net.DNSError{Err: "not in DNS", Name: name, IsNotFound: true}
	}
	ctx, cancel := context.WithTimeout(ctx, dnsTimeout)
	defer cancel()
	// Rooted, or the system's search domains would be tried too.
	_, addrs, err := (&net.Resolver{PreferGo: true, Dial: p.dialDNS}).LookupSRV(ctx, service, "tcp", strings.TrimSuffix(name, ".")+".")
	return addrs, err
}

// inDNS is whether name is looked up in DNS at all, rather than by the
// network the proxy leads to.
func inDNS(name string) bool {
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	return !strings.HasSuffix(name, ".onion") && !strings.HasSuffix(name, ".i2p") && net.ParseIP(strings.Trim(name, "[]")) == nil
}

// dialDNS is a net.Resolver's Dial: to one of dnsServers, in place of the
// system's. The resolver speaks DNS over TCP to what isn't a PacketConn.
func (p *Proxy) dialDNS(ctx context.Context, _, _ string) (net.Conn, error) {
	var errs []error
	for _, server := range dnsServers {
		conn, err := p.dialTLS(ctx, server, dnsRoots)
		if err == nil {
			return conn, nil
		}
		errs = append(errs, fmt.Errorf("DNS server %s: %w", server, err))
	}
	return nil, errors.Join(errs...)
}

// dialTLS connects to address and negotiates TLS with it, by base if it isn't
// nil.
func (p *Proxy) dialTLS(ctx context.Context, address string, base *tls.Config) (net.Conn, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	raw, err := p.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	cfg := base.Clone()
	if cfg == nil {
		cfg = &tls.Config{}
	}
	cfg.ServerName, cfg.MinVersion = host, tls.VersionTLS12
	conn := tls.Client(raw, cfg)
	if err := conn.HandshakeContext(ctx); err != nil {
		raw.Close()
		return nil, err
	}
	return conn, nil
}

// httpClients are the Clients made so far, by setting: each keeps its
// connections for the next request.
var httpClients sync.Map

// Client is an HTTP client through the proxy at setting, failing every
// request if there's something wrong with it. With none it's direct.
func Client(setting string, direct *http.Client) *http.Client {
	if setting == "" {
		return direct
	}
	if c, ok := httpClients.Load(setting); ok {
		return c.(*http.Client)
	}
	p, err := Parse(setting)
	if err != nil {
		return &http.Client{Transport: failing{err}}
	}
	c, _ := httpClients.LoadOrStore(setting, p.Client(nil))
	return c.(*http.Client)
}

// Client is an HTTP client through p, or direct if p is nil.
func (p *Proxy) Client(direct *http.Client) *http.Client {
	if p == nil {
		return direct
	}
	return &http.Client{Transport: &http.Transport{
		DialContext:         p.DialContext,
		ForceAttemptHTTP2:   true,
		TLSHandshakeTimeout: 30 * time.Second,
		MaxIdleConns:        10,
		IdleConnTimeout:     30 * time.Second,
	}}
}

type failing struct{ err error }

func (f failing) RoundTrip(*http.Request) (*http.Response, error) { return nil, f.err }

// relayDialTimeout bounds connecting to a TURN server.
const relayDialTimeout = 20 * time.Second

// RelayDialer connects to TURN servers through p; the addresses in overTLS
// (host:port) with TLS, which pion leaves to the dialer.
type RelayDialer struct {
	Proxy   *Proxy
	OverTLS map[string]bool
}

// Dial is proxy.Dialer's.
func (d RelayDialer) Dial(network, address string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), relayDialTimeout)
	defer cancel()
	if d.OverTLS[address] {
		return d.Proxy.dialTLS(ctx, address, nil)
	}
	return d.Proxy.DialContext(ctx, network, address)
}
