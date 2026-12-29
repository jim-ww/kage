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
		{"tie-break", transportInfo, JingleTieBreak,
			[]string{`type="error"`, `type="cancel"`, "conflict", `<tie-break xmlns="urn:xmpp:jingle:errors:1">`}},
		{"bad request", transportInfo, JingleBadRequest,
			[]string{`type="error"`, `type="modify"`, "bad-request"}},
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

func TestMalformedSessionInitiate(t *testing.T) {
	const (
		rtp = `<description xmlns="urn:xmpp:jingle:apps:rtp:1" media="audio"/>`
		ice = `<transport xmlns="urn:xmpp:jingle:transports:ice-udp:1"/>`
	)
	initiate := func(contents string) string {
		return `<jingle xmlns="urn:xmpp:jingle:1" action="session-initiate" sid="s1">` + contents + `</jingle>`
	}
	for _, tc := range []struct {
		name, payload string
		bad           bool
	}{
		{"no content", initiate(""), true},
		{"no description", initiate(`<content creator="initiator" name="a">` + ice + `</content>`), true},
		{"no transport", initiate(`<content creator="initiator" name="a">` + rtp + `</content>`), true},
		{"no name", initiate(`<content creator="initiator">` + rtp + ice + `</content>`), true},
		{"bad creator", initiate(`<content creator="me" name="a">` + rtp + ice + `</content>`), true},
		{"no session disposition", initiate(`<content creator="initiator" name="a" disposition="early-session">` + rtp + ice + `</content>`), true},
		{"rtp over ice", initiate(`<content creator="initiator" name="a">` + rtp + ice + `</content>`), false},
		{"disposition session", initiate(`<content creator="initiator" name="a" disposition="session">` + rtp + ice + `</content>`), false},
		// An application kage doesn't do is well-formed: it's acknowledged,
		// then terminated as unsupported.
		{"other application", initiate(`<content creator="initiator" name="a"><description xmlns="urn:xmpp:jingle:apps:file-transfer:5"/><transport xmlns="urn:xmpp:jingle:transports:s5b:1"/></content>`), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply, ev := serveJingleIQ(t, tc.payload)
			if got := strings.Contains(reply, "bad-request"); got != tc.bad {
				t.Errorf("reply %s, bad-request %v, want %v", reply, got, tc.bad)
			}
			if tc.bad && ev != nil {
				t.Errorf("emitted %#v for a malformed initiate", ev)
			}
		})
	}
}

func TestJingleContentOtherNotSent(t *testing.T) {
	ct := JingleContent{Creator: "initiator", Name: "a", Other: []readOnlyChild{{XMLName: xml.Name{Space: "urn:example", Local: "description"}}}}
	out, err := xml.Marshal(ct)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "urn:example") {
		t.Errorf("marshaled %s", out)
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
