//go:build !linux

package xmpp

import "net"

// sendQueue is nil: the send queue's length is read only on Linux, and
// elsewhere only what's read counts as the connection moving.
func sendQueue(net.Conn) func() (int, bool) { return nil }
