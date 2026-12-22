package xmpp

import (
	"net"
	"time"
)

// streamConn is the connection under a stream, ignoring the write deadline
// mellium sets to abort a write whose context ended. mellium sets it from a
// goroutine that can run after that write is done, so it fails whatever
// write is under way then, and a failed TLS write ends the stream. A write
// cut off part way would break the stream anyway: a stuck one ends when the
// connection is closed (Kill, Close). It sits under TLS (see dialStream),
// where TLS passes mellium's deadlines down to it.
type streamConn struct{ net.Conn }

func (c streamConn) SetWriteDeadline(t time.Time) error {
	if isAbortDeadline(t) {
		return nil
	}
	return c.Conn.SetWriteDeadline(t)
}

// isAbortDeadline reports whether t is mellium's deadline for aborting a
// write: one long past, not a real time limit.
func isAbortDeadline(t time.Time) bool {
	return !t.IsZero() && t.Before(time.Unix(0, 0).AddDate(1, 0, 0))
}
