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
type traffic struct {
	read, written atomic.Int64
	// queued is how much of what was written the peer hasn't acknowledged
	// yet (the socket's send queue); nil where the system doesn't say.
	queued func() (int, bool)
}

// moved is a count that changes whenever anything is read, or the peer
// acknowledges anything written. A write alone isn't progress: on a dead
// connection writes still succeed, into the send queue.
func (t *traffic) moved() int64 {
	if t == nil {
		return 0
	}
	n := t.read.Load()
	if t.queued != nil {
		if q, ok := t.queued(); ok {
			n += t.written.Load() - int64(q)
		}
	}
	return n
}

// allAcked reports whether the peer acknowledged everything written: the
// connection is alive under the stream. known is false where the system
// doesn't say.
func (t *traffic) allAcked() (acked, known bool) {
	if t == nil || t.queued == nil {
		return false, false
	}
	q, ok := t.queued()
	return ok && q == 0, ok
}

func newStreamConn(c net.Conn) streamConn {
	return streamConn{Conn: c, traffic: &traffic{queued: sendQueue(c)}}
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
