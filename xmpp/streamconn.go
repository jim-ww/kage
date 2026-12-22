package xmpp

import (
	"crypto/tls"
	"net"
	"time"

	"mellium.im/xmpp"
)

// streamConn is the connection under a stream, ignoring the write deadline
// mellium sets to abort a write whose context ended. mellium sets it from a
// goroutine that can run after that write is done, so it fails whatever
// write is under way then, and a failed TLS write ends the stream. A write
// cut off part way would break the stream anyway: a stuck one ends when the
// connection is closed (Kill, Close).
type streamConn struct{ net.Conn }

// newStreamConn wraps conn, with the state a session on it starts in:
// mellium only sees a connection dialed with direct TLS (XEP-0368) as
// secure when it is a *tls.Conn, which the wrapper hides, and would then
// wait for StartTLS the server never offers on it.
func newStreamConn(conn net.Conn) (streamConn, xmpp.SessionState) {
	if _, ok := conn.(*tls.Conn); ok {
		return streamConn{conn}, xmpp.Secure
	}
	return streamConn{conn}, 0
}

func (c streamConn) SetWriteDeadline(t time.Time) error {
	if isAbortDeadline(t) {
		return nil
	}
	return c.Conn.SetWriteDeadline(t)
}

// ConnectionState is a direct TLS connection's, for SASL channel binding
// (SCRAM-*-PLUS); zero on plain TCP.
func (c streamConn) ConnectionState() tls.ConnectionState {
	if tc, ok := c.Conn.(*tls.Conn); ok {
		return tc.ConnectionState()
	}
	return tls.ConnectionState{}
}

// isAbortDeadline reports whether t is mellium's deadline for aborting a
// write: one long past, not a real time limit.
func isAbortDeadline(t time.Time) bool {
	return !t.IsZero() && t.Before(time.Unix(0, 0).AddDate(1, 0, 0))
}
