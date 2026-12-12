package xmpp

import (
	"bufio"
	"context"
	"encoding/xml"
	"fmt"
	"net"
	"testing"
	"time"

	"mellium.im/xmpp"
	"mellium.im/xmpp/jid"
)

// csiSession is a Client on a stream whose server lists features, and
// the names of the top-level elements the client then sends it.
func csiSession(t *testing.T, features string) (*Client, <-chan string) {
	t.Helper()
	clientConn, serverConn := net.Pipe()
	t.Cleanup(func() { clientConn.Close(); serverConn.Close() })
	sent := make(chan string, 8)
	go func() {
		r := bufio.NewReader(serverConn)
		dec := xml.NewDecoder(r)
		for { // up to the client's stream header
			tok, err := dec.Token()
			if err != nil {
				return
			}
			if _, ok := tok.(xml.StartElement); ok {
				break
			}
		}
		fmt.Fprintf(serverConn, `<stream:stream xmlns="jabber:client" xmlns:stream="http://etherx.jabber.org/streams" version="1.0" from="example.test" id="s1"><stream:features>%s</stream:features>`, features)
		for {
			tok, err := dec.Token()
			if err != nil {
				return
			}
			if start, ok := tok.(xml.StartElement); ok {
				sent <- start.Name.Space + " " + start.Name.Local
				if err := dec.Skip(); err != nil {
					return
				}
			}
		}
	}()
	j := jid.MustParse("alice@example.test/laptop")
	session, err := xmpp.NewSession(context.Background(), j.Domain(), j, clientConn, xmpp.Secure|xmpp.Authn,
		xmpp.NewNegotiator(func(*xmpp.Session, *xmpp.StreamConfig) xmpp.StreamConfig {
			return xmpp.StreamConfig{Features: []xmpp.StreamFeature{csiFeature}}
		}))
	if err != nil {
		t.Fatal(err)
	}
	return &Client{JID: j, session: session}, sent
}

// TestSetActive checks kage says only changes of its state, and only to
// a server that offers CSI (XEP-0352).
func TestSetActive(t *testing.T) {
	ctx := t.Context()
	c, sent := csiSession(t, `<csi xmlns="urn:xmpp:csi:0"/>`)
	for _, active := range []bool{true, false, false, true} {
		if err := c.SetActive(ctx, active); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []string{csiNS + " inactive", csiNS + " active"} {
		select {
		case got := <-sent:
			if got != want {
				t.Errorf("sent %q, want %q", got, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("nothing sent, want %q", want)
		}
	}
	select {
	case got := <-sent:
		t.Errorf("also sent %q", got)
	case <-time.After(100 * time.Millisecond):
	}

	c, sent = csiSession(t, ``)
	if err := c.SetActive(ctx, false); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-sent:
		t.Errorf("server without CSI sent %q", got)
	case <-time.After(100 * time.Millisecond):
	}
}
