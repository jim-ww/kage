package xmpp

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strconv"
	"sync"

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
// tlsConfig, if not nil, also verifies direct TLS.
func dialStream(ctx context.Context, j jid.JID, tlsConfig *tls.Config) (net.Conn, *traffic, error) {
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
		tlsAddrs, tlsAbsent, tlsErr = lookupXMPPService(ctx, "xmpps-client", domain)
	}()
	go func() {
		defer wg.Done()
		plainAddrs, plainAbsent, plainErr = lookupXMPPService(ctx, "xmpp-client", domain)
	}()
	wg.Wait()
	if tlsErr != nil && plainErr != nil {
		return nil, nil, errors.Join(tlsErr, plainErr)
	}
	candidates := dialCandidates(domain, tlsAddrs, plainAddrs, tlsAbsent, plainAbsent)
	if len(candidates) == 0 {
		return nil, nil, fmt.Errorf("no xmpp service found at %s", domain)
	}

	var d net.Dialer
	var err error
	for _, c := range candidates {
		addr := net.JoinHostPort(c.srv.Target, strconv.FormatUint(uint64(c.srv.Port), 10))
		raw, e := d.DialContext(ctx, "tcp", addr)
		if e != nil {
			err = e
			continue
		}
		sc := newStreamConn(raw)
		if !c.directTLS {
			return sc, sc.traffic, nil
		}
		conn := tls.Client(sc, directTLSConfig(tlsConfig, domain))
		if e := conn.HandshakeContext(ctx); e != nil {
			raw.Close()
			err = e
			continue
		}
		return conn, sc.traffic, nil
	}
	return nil, nil, err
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
func lookupXMPPService(ctx context.Context, service, domain string) (addrs []*net.SRV, absent bool, err error) {
	_, addrs, err = net.DefaultResolver.LookupSRV(ctx, service, "tcp", domain)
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
