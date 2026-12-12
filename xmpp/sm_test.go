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
	sm := newStreamMgmt(func() { requests <- struct{}{} })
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

	if !sm.ack(1) || len(sm.unacked) != 1 || !strings.Contains(string(sm.unacked[0]), "id='2'") {
		t.Errorf("after <a h='1'/>, unacked = %q", sm.unacked)
	}
	if sm.ack(3) {
		t.Error("an ack of more than was sent was taken")
	}
	if !sm.ack(2) || len(sm.unacked) != 0 {
		t.Errorf("after <a h='2'/>, unacked = %q", sm.unacked)
	}

	readAll(sm, `<failed xmlns='urn:xmpp:sm:3'/>`)
	wroteAll(sm, `<message/>`)
	if _, ok := sm.receivedCount(); ok || len(sm.unacked) != 0 {
		t.Error("still counting after <failed/>")
	}
}

// TestStreamMgmtWraps: counts wrap at 2^32 (XEP-0198 §4).
func TestStreamMgmtWraps(t *testing.T) {
	sm := newStreamMgmt(nil)
	wroteAll(sm, smStream+`<enable xmlns='urn:xmpp:sm:3'/><iq/><iq/><iq/>`)
	sm.acked = 1<<32 - 2
	if !sm.ack(0) || len(sm.unacked) != 1 {
		t.Errorf("ack across the wrap: unacked = %d, want 1", len(sm.unacked))
	}
}
