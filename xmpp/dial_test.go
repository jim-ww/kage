package xmpp

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"testing"
	"time"
)

// TestSilentAddressPassedOver: an address that takes the connection and
// says nothing is left for the next one.
func TestSilentAddressPassedOver(t *testing.T) {
	timeout := DialTimeout
	t.Cleanup(func() { DialTimeout = timeout })
	DialTimeout = 200 * time.Millisecond

	listen := func(serve func(net.Conn)) dialCandidate {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ln.Close() })
		go func() {
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				go serve(conn)
			}
		}()
		port := uint16(ln.Addr().(*net.TCPAddr).Port)
		return dialCandidate{srv: &net.SRV{Target: "127.0.0.1", Port: port}, directTLS: true}
	}
	silent := listen(func(conn net.Conn) { _, _ = io.Copy(io.Discard, conn) })
	cert := selfSignedCert(t)
	answering := listen(func(conn net.Conn) {
		_ = tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{cert}}).Handshake()
	})

	conn, _, err := dialFirst(context.Background(), nil, []dialCandidate{silent, answering}, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if port := uint16(conn.RemoteAddr().(*net.TCPAddr).Port); port != answering.srv.Port {
		t.Errorf("connected to port %d, want the answering one, %d", port, answering.srv.Port)
	}
}
