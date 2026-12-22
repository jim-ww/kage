package xmpp

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"math/big"
	"net"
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
	c := streamConn{inner}
	real := time.Now().Add(5 * time.Second)
	for _, d := range []time.Time{time.Unix(1, 0), {}, real, time.Now()} {
		c.SetWriteDeadline(d)
	}
	if len(inner.set) != 3 || !inner.set[0].IsZero() || !inner.set[1].Equal(real) {
		t.Errorf("deadlines set: %v", inner.set)
	}
}

// TestDirectTLSStreamNegotiates: a stream on a connection dialed with direct
// TLS (XEP-0368), where the server offers no StartTLS, gets through SASL to
// a bound session through streamConn's wrapper.
func TestDirectTLSStreamNegotiates(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	clientRaw, serverRaw := net.Pipe()
	defer clientRaw.Close()
	defer serverRaw.Close()

	serverErr := make(chan error, 1)
	go func() {
		conn := tls.Server(serverRaw, &tls.Config{Certificates: []tls.Certificate{selfSignedCert(t)}})
		s, err := xmpp.ReceiveSession(ctx, conn, xmpp.Secure, xmpp.NewNegotiator(func(*xmpp.Session, *xmpp.StreamConfig) xmpp.StreamConfig {
			return xmpp.StreamConfig{Features: []xmpp.StreamFeature{
				xmpp.SASLServer(func(*sasl.Negotiator) bool { return true }, sasl.Plain),
				xmpp.BindResource(),
			}}
		}))
		if err == nil {
			// Keep the stream open while the client checks its state.
			go s.Serve(nil)
		}
		serverErr <- err
	}()

	cfg := &tls.Config{InsecureSkipVerify: true}
	clientTLS := tls.Client(clientRaw, cfg)
	conn, state := newStreamConn(clientTLS)
	me := jid.MustParse("me@example.com")
	s, err := xmpp.NewSession(ctx, me.Domain(), me, conn, state, xmpp.NewNegotiator(func(*xmpp.Session, *xmpp.StreamConfig) xmpp.StreamConfig {
		return xmpp.StreamConfig{Features: []xmpp.StreamFeature{
			xmpp.BindResource(),
			xmpp.StartTLS(cfg),
			xmpp.SASL("", "secret", sasl.Plain),
		}}
	}))
	if err != nil {
		t.Fatalf("negotiating over direct TLS: %v", err)
	}
	defer s.Close()
	if err := <-serverErr; err != nil {
		t.Fatalf("server: %v", err)
	}
	if s.State()&(xmpp.Secure|xmpp.Authn|xmpp.Ready) != xmpp.Secure|xmpp.Authn|xmpp.Ready {
		t.Errorf("session state %v, want secure, authenticated and ready", s.State())
	}
	if s.ConnectionState().Version == 0 {
		t.Error("no TLS connection state for channel binding")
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
