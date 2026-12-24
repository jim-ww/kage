package xmpp

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mellium.im/xmpp/jid"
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
	const silence = 20 * time.Millisecond
	ctx := context.Background()

	var n atomic.Int64
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(silence / 4):
				n.Add(1)
			}
		}
	}()
	answered := make(chan error, 1)
	time.AfterFunc(10*silence, func() { answered <- nil })
	if err := waitAlive(ctx, answered, n.Load, silence); err != nil {
		t.Errorf("slow but moving: %v, want the answer", err)
	}
	close(stop)

	if err := waitAlive(ctx, make(chan error), n.Load, silence); !errors.Is(err, ErrSilent) {
		t.Errorf("nothing moving: %v, want ErrSilent", err)
	}
}
