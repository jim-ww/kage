package xmpp

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"mellium.im/xmpp"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/stream"
)

// discoServerClient is a Client whose server answers every disco#info
// query with features, or with an error if features is nil, and hands over
// every message it's sent.
func discoServerClient(t *testing.T, features []string) (*Client, <-chan messageBody) {
	t.Helper()
	clientConn, serverConn := net.Pipe()
	t.Cleanup(func() { clientConn.Close(); serverConn.Close() })
	sent := make(chan messageBody, 8)
	go func() {
		dec := xml.NewDecoder(serverConn)
		for {
			tok, err := dec.Token()
			if err != nil {
				return
			}
			start, ok := tok.(xml.StartElement)
			if !ok {
				continue
			}
			switch start.Name.Local {
			case "message":
				var msg messageBody
				if err := dec.DecodeElement(&msg, &start); err != nil {
					return
				}
				sent <- msg
			case "iq":
				var id, to string
				for _, a := range start.Attr {
					switch a.Name.Local {
					case "id":
						id = a.Value
					case "to":
						to = a.Value
					}
				}
				if err := dec.Skip(); err != nil {
					return
				}
				if features == nil {
					_, _ = fmt.Fprintf(serverConn, `<iq xmlns="jabber:client" type="error" id="%s" from="%s"><error type="cancel"><service-unavailable xmlns="urn:ietf:params:xml:ns:xmpp-stanzas"/></error></iq>`, id, to)
					continue
				}
				var vars strings.Builder
				for _, f := range features {
					fmt.Fprintf(&vars, `<feature var="%s"/>`, f)
				}
				_, _ = fmt.Fprintf(serverConn, `<iq xmlns="jabber:client" type="result" id="%s" from="%s"><query xmlns="http://jabber.org/protocol/disco#info"><identity category="client" type="pc"/>%s</query></iq>`, id, to, vars.String())
			}
		}
	}()

	ready := func(context.Context, *stream.Info, *stream.Info, *xmpp.Session, interface{}) (xmpp.SessionState, io.ReadWriter, interface{}, error) {
		return xmpp.Ready, nil, nil, nil
	}
	j := jid.MustParse("alice@example.test/laptop")
	session, err := xmpp.NewSession(context.Background(), j.Domain(), j, clientConn, 0, ready)
	if err != nil {
		t.Fatal(err)
	}
	c := &Client{JID: j, session: session, events: make(chan Event, 32)}
	c.life, c.endLife = context.WithCancel(context.Background())
	c.evCond = sync.NewCond(&c.evMu)
	c.discoMux = newDiscoMux(c.handleJingleIQ, c.handleIBB, c.handleRosterPush, c.handleBlockPush, c.handleServicesPush, c.handlePing)
	go c.serve()
	go c.forwardEvents()
	return c, sent
}

// TestReceiptRequestedOnlyOfSupportingDevice checks a receipt is asked of
// an account as is, but of a device (a full JID) only once it says it
// supports them (XEP-0184 §5.2).
func TestReceiptRequestedOnlyOfSupportingDevice(t *testing.T) {
	for _, tc := range []struct {
		name     string
		to       string
		features []string
		want     bool
	}{
		{"account", "bob@example.test", nil, true},
		{"supporting device", "room@muc.example.test/bob", []string{receiptsNS}, true},
		{"other device", "room@muc.example.test/bob", []string{"jabber:x:data"}, false},
		{"device that can't be asked", "room@muc.example.test/bob", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, sent := discoServerClient(t, tc.features)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if _, err := c.Send(ctx, tc.to, "hi", SendOptions{}); err != nil {
				t.Fatalf("Send: %v", err)
			}
			select {
			case msg := <-sent:
				if got := msg.Request != nil; got != tc.want {
					t.Errorf("receipt requested = %v, want %v", got, tc.want)
				}
			case <-ctx.Done():
				t.Fatal("no message sent")
			}
		})
	}
}
