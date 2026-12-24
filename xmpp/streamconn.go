package xmpp

import (
	"net"
	"sync/atomic"
	"time"
)

// streamConn is the connection under a stream, ignoring the write deadline
// mellium sets to abort a write whose context ended. mellium sets it from a
// goroutine that can run after that write is done, so it fails whatever
// write is under way then, and a failed TLS write ends the stream. A write
// cut off part way would break the stream anyway: a stuck one ends when the
// connection is closed (Kill, Close). It sits under TLS (see dialStream),
// where TLS passes mellium's deadlines down to it.
//
// It also counts what goes through it, for telling a slow connection from
// a dead one (see Client.CheckAlive).
type streamConn struct {
	net.Conn
	traffic *traffic
}

// traffic is the bytes a connection read and wrote, TLS records included.
type traffic struct{ read, written atomic.Int64 }

// moved is a count that changes whenever anything is read or written.
func (t *traffic) moved() int64 {
	if t == nil {
		return 0
	}
	return t.read.Load() + t.written.Load()
}

func newStreamConn(c net.Conn) streamConn {
	return streamConn{Conn: c, traffic: &traffic{}}
}

func (c streamConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if c.traffic != nil {
		c.traffic.read.Add(int64(n))
	}
	return n, err
}

func (c streamConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	if c.traffic != nil {
		c.traffic.written.Add(int64(n))
	}
	return n, err
}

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
