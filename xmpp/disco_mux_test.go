package xmpp

import (
	"bytes"
	"encoding/xml"
	"slices"
	"strings"
	"testing"
)

// serveMux runs the client's mux on iq, returning what it wrote back.
func serveMux(t *testing.T, iq string) string {
	t.Helper()
	c := &Client{events: make(chan Event, 1)}
	m := newDiscoMux(c.handleJingleIQ, c.handleRosterPush, c.handleBlockPush, c.handleServicesPush)
	dec := xml.NewDecoder(strings.NewReader(iq))
	tok, err := dec.Token()
	if err != nil {
		t.Fatal(err)
	}
	start := tok.(xml.StartElement)
	var out bytes.Buffer
	enc := xml.NewEncoder(&out)
	if err := m.HandleXMPP(iqStream{dec, enc}, &start); err != nil {
		t.Fatalf("serving %s: %v", iq, err)
	}
	enc.Flush()
	return out.String()
}

func TestCapsFeatureAdvertised(t *testing.T) {
	if !slices.Contains(discoFeatures, "http://jabber.org/protocol/caps") {
		t.Error("http://jabber.org/protocol/caps not advertised (XEP-0115 §6)")
	}
}
