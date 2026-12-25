package xmpp

import (
	"net"
	"syscall"

	"golang.org/x/sys/unix"
)

// sendQueue is how many bytes written to c its peer hasn't acknowledged
// yet (SIOCOUTQ: for TCP, unsent and unacknowledged), or nil for a
// connection that isn't a socket.
func sendQueue(c net.Conn) func() (int, bool) {
	sc, ok := c.(syscall.Conn)
	if !ok {
		return nil
	}
	raw, err := sc.SyscallConn()
	if err != nil {
		return nil
	}
	return func() (int, bool) {
		var n int
		var ioErr error
		if err := raw.Control(func(fd uintptr) {
			n, ioErr = unix.IoctlGetInt(int(fd), unix.SIOCOUTQ)
		}); err != nil || ioErr != nil {
			return 0, false
		}
		return n, true
	}
}
