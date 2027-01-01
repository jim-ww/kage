package xmpp

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/jim-ww/kage/socks"
	"mellium.im/xmpp/jid"
)

// dialCandidate is one address to try: a SRV record, and whether TLS starts
// right away on it (XEP-0368) or is negotiated with StartTLS.
type dialCandidate struct {
	srv       *net.SRV
	directTLS bool
}

// dialStream connects to j's server the way mellium's dial.Client does
// (RFC 6120 §3.2, XEP-0368), but with streamConn under TLS instead of over
// it: mellium only treats a *tls.Conn as secure, and reads the TLS state
// SCRAM-*-PLUS binds to off it, so the connection a session gets must be one.
// tlsConfig, if not nil, also verifies direct TLS. Everything goes through
// via, lookups included.
func dialStream(ctx context.Context, j jid.JID, tlsConfig *tls.Config, via *socks.Proxy) (net.Conn, *traffic, error) {
	domain := j.Domainpart()
	var (
		wg                     sync.WaitGroup
		tlsAddrs, plainAddrs   []*net.SRV
		tlsAbsent, plainAbsent bool
		tlsErr, plainErr       error
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		tlsAddrs, tlsAbsent, tlsErr = lookupXMPPService(ctx, via, "xmpps-client", domain)
	}()
	go func() {
		defer wg.Done()
		plainAddrs, plainAbsent, plainErr = lookupXMPPService(ctx, via, "xmpp-client", domain)
	}()
	wg.Wait()
	// Not every proxy lets the DNS servers be reached: the conventional
	// ports are left to try then, through it all the same.
	if tlsErr != nil && plainErr != nil && via == nil {
		return nil, nil, errors.Join(tlsErr, plainErr)
	}
	candidates := dialCandidates(domain, tlsAddrs, plainAddrs, tlsAbsent, plainAbsent)
	if len(candidates) == 0 {
		return nil, nil, fmt.Errorf("no xmpp service found at %s", domain)
	}

	return dialFirst(ctx, via, candidates, directTLSConfig(tlsConfig, domain))
}

// dialFirst connects to the first of candidates that answers.
func dialFirst(ctx context.Context, via *socks.Proxy, candidates []dialCandidate, tlsConfig *tls.Config) (conn net.Conn, t *traffic, err error) {
	for _, c := range candidates {
		if conn, t, err = c.dial(ctx, via, tlsConfig); err == nil {
			return conn, t, nil
		}
	}
	return nil, nil, err
}

func (c dialCandidate) dial(ctx context.Context, via *socks.Proxy, tlsConfig *tls.Config) (net.Conn, *traffic, error) {
	ctx, cancel := context.WithTimeoutCause(ctx, DialTimeout, errNoAnswer)
	defer cancel()
	raw, err := via.DialContext(ctx, "tcp", net.JoinHostPort(c.srv.Target, strconv.FormatUint(uint64(c.srv.Port), 10)))
	if err != nil {
		return nil, nil, err
	}
	sc := newStreamConn(raw)
	if !c.directTLS {
		return sc, sc.traffic, nil
	}
	conn := tls.Client(sc, tlsConfig)
	if err := conn.HandshakeContext(ctx); err != nil {
		raw.Close()
		return nil, nil, cmp.Or(context.Cause(ctx), err)
	}
	return conn, sc.traffic, nil
}

var (
	// DialTimeout is how long each of a server's addresses has to take a
	// connection, direct TLS included, before the next is tried.
	DialTimeout = 20 * time.Second
	// LoginTimeout is how long a connected server has to log us in.
	LoginTimeout = 60 * time.Second
)

var errNoAnswer = errors.New("the server didn't answer in time")

// limitLogin closes conn once ctx ends or LoginTimeout passes, until done is
// called, which returns why it did, else the err it's given. The returned
// ctx isn't enough: mellium's own abort of a read resets at once and is lost.
func limitLogin(ctx context.Context, conn net.Conn) (_ context.Context, done func(err error) error) {
	ctx, cancel := context.WithTimeoutCause(ctx, LoginTimeout, errNoAnswer)
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	return ctx, func(err error) error {
		defer cancel()
		if stop() {
			return err
		}
		return context.Cause(ctx)
	}
}

// dialCandidates orders the addresses to try: direct TLS records first
// (XEP-0368 lets a client prefer one kind), then StartTLS ones. The
// conventional ports stand in only when neither lookup answered: not after
// any SRV answer (RFC 6120 §3.2.1), and never once a "." record said a
// service isn't offered (XEP-0368 §5).
func dialCandidates(domain string, tlsAddrs, plainAddrs []*net.SRV, tlsAbsent, plainAbsent bool) []dialCandidate {
	var out []dialCandidate
	for _, srv := range tlsAddrs {
		out = append(out, dialCandidate{srv: srv, directTLS: true})
	}
	for _, srv := range plainAddrs {
		out = append(out, dialCandidate{srv: srv})
	}
	if len(out) > 0 || tlsAbsent || plainAbsent {
		return out
	}
	// StartTLS's first: RFC 6120 §3.2.2 asks for it, 5223 is convention.
	return []dialCandidate{
		{srv: &net.SRV{Target: domain, Port: 5222}},
		{srv: &net.SRV{Target: domain, Port: 5223}, directTLS: true},
	}
}

// lookupXMPPService looks up service's SRV records for domain. absent
// reports a lone "." target: the service is decidedly not offered (RFC
// 2782). No records at all is neither absent nor an error.
func lookupXMPPService(ctx context.Context, via *socks.Proxy, service, domain string) (addrs []*net.SRV, absent bool, err error) {
	addrs, err = via.LookupSRV(ctx, service, domain)
	if err != nil {
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
			return nil, false, nil
		}
		return nil, false, err
	}
	if len(addrs) == 1 && addrs[0].Target == "." {
		return nil, true, nil
	}
	return addrs, false, nil
}

// directTLSConfig is base (nil for the system roots) for a direct TLS
// connection to domain: its name for SNI and verification, and the
// xmpp-client ALPN protocol XEP-0368 asks for.
func directTLSConfig(base *tls.Config, domain string) *tls.Config {
	var cfg *tls.Config
	if base != nil {
		cfg = base.Clone()
	} else {
		cfg = &tls.Config{}
	}
	if cfg.ServerName == "" {
		cfg.ServerName = domain
	}
	if cfg.MinVersion == 0 {
		cfg.MinVersion = tls.VersionTLS12
	}
	if len(cfg.NextProtos) == 0 {
		cfg.NextProtos = []string{"xmpp-client"}
	}
	return cfg
}
