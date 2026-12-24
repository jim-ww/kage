package xmpp

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

type scanned struct {
	name, raw string
}

func scanAll(chunks ...string) []scanned {
	var got []scanned
	s := xmlScanner{capture: true, element: func(name string, raw []byte) {
		got = append(got, scanned{name, string(raw)})
	}}
	for _, c := range chunks {
		s.scan([]byte(c))
	}
	return got
}

// TestXMLScanner: elements directly inside the stream are reported whole as
// they end, however the bytes are split, and a new stream header (after
// STARTTLS or SASL) starts over.
func TestXMLScanner(t *testing.T) {
	stream := `<?xml version='1.0'?><stream:stream xmlns='jabber:client' xmlns:stream='http://etherx.jabber.org/streams' id="a>b">` +
		`<stream:features><starttls xmlns='urn:ietf:params:xml:ns:xmpp-tls'/></stream:features>` +
		`<proceed xmlns='urn:ietf:params:xml:ns:xmpp-tls'/>` +
		`<?xml version='1.0'?><stream:stream xmlns='jabber:client' xmlns:stream='http://etherx.jabber.org/streams'>` +
		"\n " + `<message to='bob@example.test' id='m/1'><body>a &lt; b > c <!-- </message> --></body><x a="/>" b='">'/><![CDATA[</message>]]></message>` +
		`<r xmlns='urn:xmpp:sm:3'/>` +
		`<iq type="result" id="1"/>` +
		`</stream:stream>`
	want := []scanned{
		{"features", `<stream:features><starttls xmlns='urn:ietf:params:xml:ns:xmpp-tls'/></stream:features>`},
		{"proceed", `<proceed xmlns='urn:ietf:params:xml:ns:xmpp-tls'/>`},
		{"message", `<message to='bob@example.test' id='m/1'><body>a &lt; b > c <!-- </message> --></body><x a="/>" b='">'/><![CDATA[</message>]]></message>`},
		{"r", `<r xmlns='urn:xmpp:sm:3'/>`},
		{"iq", `<iq type="result" id="1"/>`},
	}
	if got := scanAll(stream); !reflect.DeepEqual(got, want) {
		t.Errorf("whole:\n got %q\nwant %q", got, want)
	}
	var bytes []string
	for _, b := range []byte(stream) {
		bytes = append(bytes, string(b))
	}
	if got := scanAll(bytes...); !reflect.DeepEqual(got, want) {
		t.Errorf("byte by byte:\n got %q\nwant %q", got, want)
	}
}

func readAll(sm *streamMgmt, xml string) { sm.inTee().Write([]byte(xml)) }

func wroteAll(sm *streamMgmt, xml string) { sm.outTee().Write([]byte(xml)) }

const smStream = `<stream:stream xmlns='jabber:client' xmlns:stream='http://etherx.jabber.org/streams'>`

// TestStreamMgmtCounts: stanzas are counted each way only from enabling on,
// an <r/> is answered with the count when it was read, not when it's
// handled, and an <a/> drops what it acknowledges.
func TestStreamMgmtCounts(t *testing.T) {
	requests := make(chan struct{}, 8)
	sm := newStreamMgmt(func() { requests <- struct{}{} }, nil)
	readAll(sm, smStream+`<message id='early'/>`)
	wroteAll(sm, smStream+`<presence/><enable xmlns='urn:xmpp:sm:3'/>`)
	if _, ok := sm.handled(); ok {
		t.Fatal("an <r/> answered before stream management was enabled")
	}
	wroteAll(sm, `<message id='1'><body>hi</body></message><iq id='2' type='get'/>`)
	readAll(sm, `<enabled xmlns='urn:xmpp:sm:3'/><message/><presence/><r xmlns='urn:xmpp:sm:3'/><iq type='result'/>`)
	if h, ok := sm.handled(); !ok || h != 2 {
		t.Errorf("handled() = %d, %v, want 2", h, ok)
	}
	if _, ok := sm.handled(); ok {
		t.Error("one <r/> answered twice")
	}
	if h, _ := sm.receivedCount(); h != 3 {
		t.Errorf("receivedCount() = %d, want 3", h)
	}
	select {
	case <-requests:
	case <-time.After(time.Second):
		t.Error("no ack requested after the message")
	}

	handled, ok := sm.ack(1)
	if !ok || len(sm.unacked) != 1 || !strings.Contains(string(sm.unacked[0]), "id='2'") {
		t.Errorf("after <a h='1'/>, unacked = %q", sm.unacked)
	}
	if got := unackedSansRaw(messagesIn(handled)); !reflect.DeepEqual(got, []SentMessage{{ID: "1"}}) {
		t.Errorf("<a h='1'/> handled %+v, want message 1", got)
	}
	if _, ok := sm.ack(3); ok {
		t.Error("an ack of more than was sent was taken")
	}
	if handled, ok := sm.ack(2); !ok || len(sm.unacked) != 0 || len(messagesIn(handled)) != 0 {
		t.Errorf("after <a h='2'/>, unacked = %q, handled %q", sm.unacked, handled)
	}

	readAll(sm, `<failed xmlns='urn:xmpp:sm:3'/>`)
	wroteAll(sm, `<message/>`)
	if _, ok := sm.receivedCount(); ok || len(sm.unacked) != 0 {
		t.Error("still counting after <failed/>")
	}
}

// TestStreamMgmtWraps: counts wrap at 2^32 (XEP-0198 §4).
func TestStreamMgmtWraps(t *testing.T) {
	sm := newStreamMgmt(nil, nil)
	wroteAll(sm, smStream+`<enable xmlns='urn:xmpp:sm:3'/><iq/><iq/><iq/>`)
	sm.acked = 1<<32 - 2
	if _, ok := sm.ack(0); !ok || len(sm.unacked) != 1 {
		t.Errorf("ack across the wrap: unacked = %d, want 1", len(sm.unacked))
	}
}

// TestStreamMgmtResume: a stream resuming another carries on its counts,
// and what the server says it didn't get of ours is resent.
func TestStreamMgmtResume(t *testing.T) {
	prev := newStreamMgmt(nil, nil)
	wroteAll(prev, smStream+`<enable xmlns='urn:xmpp:sm:3' resume='true'/><iq id='1'/><iq id='2'/><iq id='3'/>`)
	readAll(prev, smStream+`<enabled xmlns='urn:xmpp:sm:3' id='s1' resume='true'/><message/><message/>`)
	prev.id = "s1"
	prev.ack(1)

	sm := newStreamMgmt(nil, prev)
	if sm.id != "s1" || sm.received != 2 {
		t.Fatalf("carried on id %q, received %d", sm.id, sm.received)
	}
	if _, ok := sm.resume(4); ok {
		t.Error("resumed with more handled than was sent")
	}
	sm = newStreamMgmt(nil, prev)
	resend, ok := sm.resume(2)
	if !ok || len(resend) != 1 || string(resend[0]) != "<iq id='3'/>" || !sm.resumed {
		t.Errorf("resume(2) = %q, %v", resend, ok)
	}
	// What <resumed h='2'/> newly covers was handled.
	if handled := sm.takeHandledAtConnect(); len(handled) != 1 || string(handled[0]) != "<iq id='2'/>" {
		t.Errorf("handled at resume = %q", handled)
	}
	if handled := sm.takeHandledAtConnect(); handled != nil {
		t.Errorf("handled at resume taken twice: %q", handled)
	}

	if fresh := newStreamMgmt(nil, newStreamMgmt(nil, nil)); fresh.id != "" || fresh.outOn {
		t.Error("a stream that can't be resumed was carried on")
	}
}

// TestStreamMgmtUnacked: when a stream doesn't resume the previous one,
// the messages that stream's server didn't acknowledge are kept, less those
// its <failed/> says it handled, and none are once it does resume.
func TestStreamMgmtUnacked(t *testing.T) {
	prev := newStreamMgmt(nil, nil)
	wroteAll(prev, smStream+`<enable xmlns='urn:xmpp:sm:3' resume='true'/>`+
		`<message id='m1' to='a@x'/><message id='m2' to='a@x' type='chat'><body>hi</body></message>`+
		`<iq id='q' type='get'/><message id='m3' to='r@muc.x' type='groupchat'><body>yo</body></message>`)
	prev.id = "s1"
	prev.ack(1)

	c := &Client{sm: newStreamMgmt(nil, prev)}
	want := []SentMessage{
		{To: "a@x", ID: "m2", Type: "chat"},
		{To: "r@muc.x", ID: "m3", Type: "groupchat"},
	}
	if got := unackedSansRaw(c.Unacked()); !reflect.DeepEqual(got, want) {
		t.Errorf("Unacked() = %+v, want %+v", got, want)
	}

	c.sm.handledBeforeFailure(2)
	if got := unackedSansRaw(c.Unacked()); !reflect.DeepEqual(got, want[1:]) {
		t.Errorf("after <failed h='2'/>, Unacked() = %+v, want %+v", got, want[1:])
	}
	if got := unackedSansRaw(messagesIn(c.sm.takeHandledAtConnect())); !reflect.DeepEqual(got, want[:1]) {
		t.Errorf("after <failed h='2'/>, handled %+v, want %+v", got, want[:1])
	}
	if raw := string(c.Unacked()[0].raw); raw != `<message id='m3' to='r@muc.x' type='groupchat'><body>yo</body></message>` {
		t.Errorf("kept %q", raw)
	}

	c = &Client{sm: newStreamMgmt(nil, prev)}
	if _, ok := c.sm.resume(1); !ok || len(c.Unacked()) != 0 {
		t.Errorf("after resuming, Unacked() = %+v", c.Unacked())
	}
}

func unackedSansRaw(ms []SentMessage) []SentMessage {
	for i := range ms {
		ms[i].raw = nil
	}
	return ms
}

// TestStreamMgmtNoAckRequestWhileResuming: messages resent while resuming
// don't each ask for an ack on their own - the Client they'd ask on has no
// session yet; the resend asks once itself.
func TestStreamMgmtNoAckRequestWhileResuming(t *testing.T) {
	asked := make(chan struct{}, 4)
	sm := newStreamMgmt(func() { asked <- struct{}{} }, nil)
	wroteAll(sm, smStream+`<enable xmlns='urn:xmpp:sm:3' resume='true'/>`)
	sm.resuming = true
	wroteAll(sm, `<message id='m1'/>`)
	sm.resuming = false
	select {
	case <-asked:
		t.Fatal("asked for an ack while resuming")
	case <-time.After(50 * time.Millisecond):
	}
	wroteAll(sm, `<message id='m2'/>`)
	select {
	case <-asked:
	case <-time.After(time.Second):
		t.Fatal("no ack asked for after a message")
	}
}
