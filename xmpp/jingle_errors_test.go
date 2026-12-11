package xmpp

import (
	"encoding/xml"
	"strings"
	"sync"
	"testing"

	"mellium.im/xmpp/jid"
)

func TestJingleIQVerdictErrors(t *testing.T) {
	const transportInfo = `<jingle xmlns="urn:xmpp:jingle:1" action="transport-info" sid="s1"/>`
	for _, tc := range []struct {
		name, payload string
		verdict       JingleVerdict
		want          []string
	}{
		{"unknown session", transportInfo, JingleUnknownSession,
			[]string{`type="error"`, `type="cancel"`, "item-not-found", `<unknown-session xmlns="urn:xmpp:jingle:errors:1">`}},
		{"out of order", transportInfo, JingleOutOfOrder,
			[]string{`type="error"`, `type="wait"`, "unexpected-request", `<out-of-order xmlns="urn:xmpp:jingle:errors:1">`}},
		{"unknown action", `<jingle xmlns="urn:xmpp:jingle:1" action="session-frobnicate" sid="s1"/>`, JingleOK,
			[]string{`type="error"`, `type="modify"`, "bad-request"}},
		{"unsupported info", `<jingle xmlns="urn:xmpp:jingle:1" action="session-info" sid="s1"><foo xmlns="urn:example:foo"/></jingle>`, JingleOK,
			[]string{`type="error"`, `type="modify"`, "feature-not-implemented", `<unsupported-info xmlns="urn:xmpp:jingle:errors:1">`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gotFrom string
			reply, ev := serveCheckedJingleIQ(t, func(from string, _ JingleIQ) JingleVerdict {
				gotFrom = from
				return tc.verdict
			}, tc.payload)
			for _, w := range tc.want {
				if !strings.Contains(reply, w) {
					t.Errorf("reply %s lacks %s", reply, w)
				}
			}
			if ev != nil {
				t.Errorf("emitted %#v for a refused iq", ev)
			}
			if gotFrom != "peer@example.test/phone" {
				t.Errorf("check got from %q", gotFrom)
			}
		})
	}
}

func TestJingleSessionInfoKnownAcknowledged(t *testing.T) {
	for _, payload := range []string{
		`<jingle xmlns="urn:xmpp:jingle:1" action="session-info" sid="s1"/>`,
		`<jingle xmlns="urn:xmpp:jingle:1" action="session-info" sid="s1"><ringing xmlns="urn:xmpp:jingle:apps:rtp:info:1"/></jingle>`,
		`<jingle xmlns="urn:xmpp:jingle:1" action="session-info" sid="s1"><hold xmlns="urn:xmpp:jingle:apps:rtp:info:1"/></jingle>`,
	} {
		reply, _ := serveJingleIQ(t, payload)
		if !strings.Contains(reply, `type="result"`) {
			t.Errorf("%s: reply %s, want a result", payload, reply)
		}
	}
}

// newReplyClient is a Client whose enqueued events queuedEvents reads.
func newReplyClient() *Client {
	c := &Client{}
	c.evCond = sync.NewCond(&c.evMu)
	return c
}

func queuedEvents(c *Client) []Event {
	c.evMu.Lock()
	defer c.evMu.Unlock()
	return c.evBuf
}

// replyTo runs jingleReply on iq, an answer to a Jingle IQ c sent.
func replyTo(t *testing.T, c *Client, iq string) bool {
	t.Helper()
	dec := xml.NewDecoder(strings.NewReader(iq))
	tok, err := dec.Token()
	if err != nil {
		t.Fatal(err)
	}
	start := tok.(xml.StartElement)
	return c.jingleReply(dec, &start)
}

func TestJingleReplyErrorBecomesEvent(t *testing.T) {
	c := newReplyClient()
	c.rememberJingle("id1", jid.MustParse("peer@example.test/phone").String(), JingleIQ{Action: JingleActionSessionInitiate, SID: "s1"})

	// From anyone else it isn't the answer.
	if replyTo(t, c, `<iq xmlns="jabber:client" type="error" id="id1" from="eve@example.test/x"><error type="cancel"><item-not-found xmlns="urn:ietf:params:xml:ns:xmpp-stanzas"/></error></iq>`) {
		t.Fatal("took an answer from someone else")
	}
	if !replyTo(t, c, `<iq xmlns="jabber:client" type="error" id="id1" from="peer@example.test/phone"><error type="cancel"><item-not-found xmlns="urn:ietf:params:xml:ns:xmpp-stanzas"/><unknown-session xmlns="urn:xmpp:jingle:errors:1"/></error></iq>`) {
		t.Fatal("didn't take the answer")
	}
	want := JingleErrorEvent{From: "peer@example.test/phone", SID: "s1", Action: JingleActionSessionInitiate, Condition: "item-not-found", JingleCondition: "unknown-session"}
	if evs := queuedEvents(c); len(evs) != 1 || evs[0] != want {
		t.Errorf("events = %#v, want %#v", evs, want)
	}
	// Answered once only.
	if replyTo(t, c, `<iq xmlns="jabber:client" type="result" id="id1" from="peer@example.test/phone"/>`) {
		t.Error("took a second answer")
	}
}

func TestJingleReplyResultForgotten(t *testing.T) {
	c := newReplyClient()
	c.rememberJingle("id1", "peer@example.test/phone", JingleIQ{Action: JingleActionTransportInfo, SID: "s1"})
	if !replyTo(t, c, `<iq xmlns="jabber:client" type="result" id="id1" from="peer@example.test/phone"/>`) {
		t.Fatal("didn't take the result")
	}
	if evs := queuedEvents(c); len(evs) != 0 {
		t.Errorf("events %#v for a result", evs)
	}
}
