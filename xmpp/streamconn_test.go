package xmpp

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"math/big"
	"net"
	"slices"
	"testing"
	"time"

	"mellium.im/sasl"
	"mellium.im/xmpp"
	"mellium.im/xmpp/jid"
)

type deadlineConn struct {
	net.Conn
	set []time.Time
}

func (c *deadlineConn) SetWriteDeadline(t time.Time) error {
	c.set = append(c.set, t)
	return nil
}

// TestStreamConnIgnoresAbortDeadline: mellium's deadline for aborting a
// write (one long past) never reaches the connection; real ones do.
func TestStreamConnIgnoresAbortDeadline(t *testing.T) {
	inner := &deadlineConn{}
	c := streamConn{Conn: inner}
	real := time.Now().Add(5 * time.Second)
	for _, d := range []time.Time{time.Unix(1, 0), {}, real, time.Now()} {
		c.SetWriteDeadline(d)
	}
	if len(inner.set) != 3 || !inner.set[0].IsZero() || !inner.set[1].Equal(real) {
		t.Errorf("deadlines set: %v", inner.set)
	}
}

// TestStreamNegotiatesWithChannelBinding: through streamConn, a stream
// teed like Connect's gets TLS - direct (XEP-0368) or by StartTLS - and
// authenticates, and the TLS state its session hands SCRAM-*-PLUS binds to
// the same channel as the server's end (RFC 9266's tls-exporter). mellium's
// SASL server has no -PLUS to check that itself.
func TestStreamNegotiatesWithChannelBinding(t *testing.T) {
	for _, direct := range []bool{true, false} {
		name := "starttls"
		if direct {
			name = "direct"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			clientRaw, serverRaw := net.Pipe()
			defer clientRaw.Close()
			defer serverRaw.Close()

			serverCfg := &tls.Config{Certificates: []tls.Certificate{selfSignedCert(t)}, NextProtos: []string{"xmpp-client"}}
			serverErr := make(chan error, 1)
			serverState := make(chan tls.ConnectionState, 1)
			go func() {
				var conn net.Conn = serverRaw
				state := xmpp.SessionState(0)
				if direct {
					conn, state = tls.Server(serverRaw, serverCfg), xmpp.Secure
				}
				s, err := xmpp.ReceiveSession(ctx, conn, state, xmpp.NewNegotiator(func(*xmpp.Session, *xmpp.StreamConfig) xmpp.StreamConfig {
					return xmpp.StreamConfig{Features: []xmpp.StreamFeature{
						xmpp.StartTLS(serverCfg),
						// mellium's SCRAM server never finishes: PLAIN.
						xmpp.SASLServer(func(*sasl.Negotiator) bool { return true }, sasl.Plain),
						xmpp.BindResource(),
					}}
				}))
				if err == nil {
					serverState <- s.ConnectionState()
					go s.Serve(nil)
				}
				serverErr <- err
			}()

			clientCfg := &tls.Config{ServerName: "example.com", InsecureSkipVerify: true}
			var conn net.Conn = newStreamConn(clientRaw)
			if direct {
				conn = tls.Client(conn, directTLSConfig(clientCfg, "example.com"))
			}
			var in, out bytes.Buffer
			me := jid.MustParse("me@example.com")
			s, err := xmpp.NewSession(ctx, me.Domain(), me, conn, 0, xmpp.NewNegotiator(func(*xmpp.Session, *xmpp.StreamConfig) xmpp.StreamConfig {
				return xmpp.StreamConfig{
					Features: []xmpp.StreamFeature{
						xmpp.BindResource(),
						xmpp.StartTLS(clientCfg),
						xmpp.SASL("", "secret", sasl.ScramSha256Plus, sasl.ScramSha256, sasl.Plain),
					},
					TeeIn: &in, TeeOut: &out,
				}
			}))
			if err != nil {
				t.Fatalf("negotiating: %v", err)
			}
			defer s.Close()
			if err := <-serverErr; err != nil {
				t.Fatalf("server: %v", err)
			}
			if s.State()&(xmpp.Secure|xmpp.Authn|xmpp.Ready) != xmpp.Secure|xmpp.Authn|xmpp.Ready {
				t.Errorf("session state %v, want secure, authenticated and ready", s.State())
			}
			const label = "EXPORTER-Channel-Binding"
			cs := s.ConnectionState()
			client, err := cs.ExportKeyingMaterial(label, nil, 32)
			if err != nil {
				t.Fatalf("client channel binding: %v", err)
			}
			st := <-serverState
			server, err := st.ExportKeyingMaterial(label, nil, 32)
			if err != nil {
				t.Fatalf("server channel binding: %v", err)
			}
			if !bytes.Equal(client, server) {
				t.Error("client and server channel binding differ")
			}
		})
	}
}

// TestDialCandidates: direct TLS records first, then StartTLS ones; the
// conventional ports only when no lookup answered (RFC 6120 §3.2.1), never
// after a "." record (XEP-0368 §5).
func TestDialCandidates(t *testing.T) {
	srv := func(port uint16) *net.SRV { return &net.SRV{Target: "xmpp.example.com", Port: port} }
	describe := func(cs []dialCandidate) []string {
		var out []string
		for _, c := range cs {
			out = append(out, fmt.Sprintf("%s:%d tls=%v", c.srv.Target, c.srv.Port, c.directTLS))
		}
		return out
	}
	for _, tc := range []struct {
		name                   string
		tlsAddrs, plainAddrs   []*net.SRV
		tlsAbsent, plainAbsent bool
		want                   []string
	}{
		{"both", []*net.SRV{srv(443)}, []*net.SRV{srv(5222)}, false, false,
			[]string{"xmpp.example.com:443 tls=true", "xmpp.example.com:5222 tls=false"}},
		{"no records", nil, nil, false, false,
			[]string{"example.com:5222 tls=false", "example.com:5223 tls=true"}},
		{"starttls records only", nil, []*net.SRV{srv(5222)}, false, false,
			[]string{"xmpp.example.com:5222 tls=false"}},
		{"direct tls records only", []*net.SRV{srv(5223)}, nil, false, false,
			[]string{"xmpp.example.com:5223 tls=true"}},
		{"direct tls not offered, no starttls records", nil, nil, true, false, nil},
		{"direct tls not offered", nil, []*net.SRV{srv(5222)}, true, false,
			[]string{"xmpp.example.com:5222 tls=false"}},
		{"starttls not offered", []*net.SRV{srv(5223)}, nil, false, true,
			[]string{"xmpp.example.com:5223 tls=true"}},
	} {
		got := describe(dialCandidates("example.com", tc.tlsAddrs, tc.plainAddrs, tc.tlsAbsent, tc.plainAbsent))
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// selfSignedCert is a throwaway certificate for example.com.
func selfSignedCert(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		DNSNames:     []string{"example.com"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// TestStreamConnCountsTraffic: what's read and written through it is
// counted.
func TestStreamConnCountsTraffic(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	c := newStreamConn(a)
	go func() {
		buf := make([]byte, 5)
		io.ReadFull(b, buf)
		b.Write([]byte("abc"))
	}()
	if _, err := c.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 3)
	if _, err := io.ReadFull(c, buf); err != nil {
		t.Fatal(err)
	}
	if r, w := c.traffic.read.Load(), c.traffic.written.Load(); r != 3 || w != 5 {
		t.Errorf("read %d, written %d; want 3, 5", r, w)
	}
}

// TestTrafficMovedCountsOnlyAcknowledgedWrites: a write moves the count only
// once the peer acknowledges it, and reads always do; without a send queue
// to read, only reads.
func TestTrafficMovedCountsOnlyAcknowledgedWrites(t *testing.T) {
	queued := 0
	tr := &traffic{queued: func() (int, bool) { return queued, true }}

	before := tr.moved()
	tr.written.Add(100)
	queued = 100
	if tr.moved() != before {
		t.Error("an unacknowledged write moved the count")
	}
	if acked, known := tr.allAcked(); acked || !known {
		t.Errorf("allAcked() = %v, %v with 100 queued; want false, true", acked, known)
	}
	queued = 40
	if tr.moved() == before {
		t.Error("an acknowledged write didn't move the count")
	}
	queued = 0
	if acked, _ := tr.allAcked(); !acked {
		t.Error("allAcked() false with nothing queued")
	}

	before = tr.moved()
	tr.read.Add(1)
	if tr.moved() == before {
		t.Error("a read didn't move the count")
	}

	blind := &traffic{}
	blind.written.Add(100)
	if blind.moved() != 0 {
		t.Error("a write moved the count with no send queue to read")
	}
	if _, known := blind.allAcked(); known {
		t.Error("allAcked() known with no send queue to read")
	}
}
