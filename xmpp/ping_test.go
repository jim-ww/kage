package xmpp

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"mellium.im/xmpp"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/stream"
)

func TestPingAnswered(t *testing.T) {
	c := &Client{JID: jid.MustParse("alice@example.test/kage"), events: make(chan Event, 1)}
	c.SetReceiptPolicy(func(bare string) bool { return bare == "bob@example.test" })
	for _, tc := range []struct {
		from, want string
	}{
		{"example.test", `type="result"`},
		{"alice@example.test/phone", `type="result"`},
		{"bob@example.test/phone", `type="result"`},
		{"eve@example.test/x", "service-unavailable"},
	} {
		reply := serveMuxAs(t, c, `<iq xmlns="jabber:client" type="get" id="p" from="`+tc.from+`"><ping xmlns="urn:xmpp:ping"/></iq>`)
		if !strings.Contains(reply, tc.want) {
			t.Errorf("ping from %s: %s, want %s", tc.from, reply, tc.want)
		}
	}
}

// TestWaitAlive: a ping's answer is waited for while anything moves on the
// connection, and given up on after a whole silence with nothing moving.
func TestWaitAlive(t *testing.T) {
	const silence = time.Millisecond
	ctx := context.Background()

	answered := make(chan error, 1)
	var n int64
	moving := func() int64 { // since every look before
		if n++; n == 10 {
			answered <- nil
		}
		return n
	}
	if err := waitAlive(ctx, answered, moving, silence); err != nil {
		t.Errorf("slow but moving: %v, want the answer", err)
	}

	still := func() int64 { return n }
	if err := waitAlive(ctx, make(chan error), still, silence); !errors.Is(err, ErrSilent) {
		t.Errorf("nothing moving: %v, want ErrSilent", err)
	}
}

// TestCheckAliveTellsBrokenStreamFromDeadConnection: an unanswered ping is
// a broken stream if the server acknowledged everything we wrote, a dead
// connection if not (RFC 6120 §4.6.1, §4.6.2).
func TestCheckAliveTellsBrokenStreamFromDeadConnection(t *testing.T) {
	for _, tc := range []struct {
		queued int
		want   error
	}{
		{0, ErrBrokenStream},
		{10, ErrSilent},
	} {
		c := silentServerClient(t)
		c.traffic = &traffic{queued: func() (int, bool) { return tc.queued, true }}
		if err := c.CheckAlive(context.Background(), 20*time.Millisecond); !errors.Is(err, tc.want) {
			t.Errorf("%d queued: %v, want %v", tc.queued, err, tc.want)
		}
	}
}

// TestEndBrokenSendsConnectionTimeout: a broken stream is ended with a
// <connection-timeout/> stream error and the stream's close, then the
// connection is closed (RFC 6120 §4.6.2).
func TestEndBrokenSendsConnectionTimeout(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	t.Cleanup(func() { clientConn.Close(); serverConn.Close() })
	got := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(serverConn)
		got <- string(b)
	}()
	ready := func(context.Context, *stream.Info, *stream.Info, *xmpp.Session, interface{}) (xmpp.SessionState, io.ReadWriter, interface{}, error) {
		return xmpp.Ready, nil, nil, nil
	}
	j := jid.MustParse("alice@example.test/laptop")
	session, err := xmpp.NewSession(context.Background(), j.Domain(), j, clientConn, 0, ready)
	if err != nil {
		t.Fatal(err)
	}
	c := &Client{JID: j, session: session}

	c.EndBroken()
	select {
	case out := <-got:
		if !strings.Contains(out, "<connection-timeout") || !strings.HasSuffix(out, "</stream:stream>") {
			t.Errorf("wrote %q, want a connection-timeout stream error and the stream's close", out)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("connection not closed")
	}
	if c.Closed() {
		t.Error("marked closed on purpose: it wouldn't be reconnected")
	}
}
