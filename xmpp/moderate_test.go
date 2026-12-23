package xmpp

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	"mellium.im/xmpp"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/stream"
)

// moderateIQ is what a moderator's retraction sends the room.
type moderateIQ struct {
	To       string `xml:"to,attr"`
	Type     string `xml:"type,attr"`
	ID       string `xml:"id,attr"`
	Moderate struct {
		ID      string    `xml:"id,attr"`
		Retract *struct{} `xml:"urn:xmpp:message-retract:1 retract"`
	} `xml:"urn:xmpp:message-moderate:1 moderate"`
}

// TestModerateRequest checks a moderator's retraction asks the room, by
// the stanza ID it gave, to retract the message (XEP-0425 §3, Example 4),
// and the room's refusal comes back as an error.
func TestModerateRequest(t *testing.T) {
	for _, refuse := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		ours, theirs := net.Pipe()
		defer ours.Close()
		defer theirs.Close()
		me := jid.MustParse("me@example.test/laptop")
		ready := func(context.Context, *stream.Info, *stream.Info, *xmpp.Session, any) (xmpp.SessionState, io.ReadWriter, any, error) {
			return xmpp.Ready, nil, nil, nil
		}
		session, err := xmpp.NewSession(ctx, me.Domain(), me, ours, xmpp.Ready, ready)
		if err != nil {
			t.Fatal(err)
		}
		go session.Serve(nil)
		c := &Client{JID: me.Bare(), session: session}

		sent := make(chan moderateIQ, 1)
		go func() {
			dec := xml.NewDecoder(theirs)
			for {
				tok, err := dec.Token()
				if err != nil {
					return
				}
				start, ok := tok.(xml.StartElement)
				if !ok || start.Name.Local != "iq" {
					continue
				}
				var iq moderateIQ
				if err := dec.DecodeElement(&iq, &start); err != nil {
					return
				}
				sent <- iq
				reply := fmt.Sprintf(`<iq xmlns='jabber:client' type='result' id='%s' from='room@muc.example.test'/>`, iq.ID)
				if refuse {
					reply = fmt.Sprintf(`<iq xmlns='jabber:client' type='error' id='%s' from='room@muc.example.test'><error type='auth'><forbidden xmlns='urn:ietf:params:xml:ns:xmpp-stanzas'/></error></iq>`, iq.ID)
				}
				io.WriteString(theirs, reply)
			}
		}()
		err = c.Moderate(ctx, "room@muc.example.test", "s1")
		if got := err != nil; got != refuse {
			t.Errorf("refused %v: err = %v", refuse, err)
		}
		req := <-sent
		if req.To != "room@muc.example.test" || req.Type != "set" || req.Moderate.ID != "s1" || req.Moderate.Retract == nil {
			t.Errorf("request = %+v", req)
		}
	}
}
