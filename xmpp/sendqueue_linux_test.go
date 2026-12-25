package xmpp

import (
	"net"
	"testing"
	"time"
)

// TestSendQueue: over real TCP, what the peer acknowledged leaves the send
// queue; what it can't take in stays there.
func TestSendQueue(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	// The peer reads nothing.
	ln.(*net.TCPListener).SetDeadline(time.Now().Add(5 * time.Second))
	accepted := make(chan net.Conn, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			close(accepted)
			return
		}
		accepted <- c
	}()
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	peer := <-accepted
	if peer == nil {
		t.Fatal("accept failed")
	}
	defer peer.Close()

	queued := sendQueue(conn)
	if queued == nil {
		t.Fatal("no send queue for a TCP connection")
	}
	if n, ok := queued(); !ok || n != 0 {
		t.Fatalf("fresh connection: queued %d, %v; want 0, true", n, ok)
	}

	// Taken in by the peer's kernel, so acknowledged, though unread.
	if _, err := conn.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	waitQueued(t, queued, func(n int) bool { return n == 0 }, "acknowledged write still queued")

	// More than the peer can take in stays queued.
	peer.(*net.TCPConn).SetReadBuffer(4096)
	conn.(*net.TCPConn).SetWriteBuffer(1 << 20)
	conn.SetWriteDeadline(time.Now().Add(time.Second))
	buf := make([]byte, 1<<16)
	for {
		if _, err := conn.Write(buf); err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				break
			}
			t.Fatal(err)
		}
	}
	waitQueued(t, queued, func(n int) bool { return n > 0 }, "nothing queued past what the peer can take in")
}

func waitQueued(t *testing.T, queued func() (int, bool), want func(int) bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		n, ok := queued()
		if ok && want(n) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: queued %d, %v", msg, n, ok)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
