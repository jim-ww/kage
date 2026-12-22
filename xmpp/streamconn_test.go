package xmpp

import (
	"net"
	"testing"
	"time"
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
