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
	return serveMuxAs(t, &Client{events: make(chan Event, 1)}, iq)
}

// serveMuxAs is serveMux with c's handlers.
func serveMuxAs(t *testing.T, c *Client, iq string) string {
	t.Helper()
	m := newDiscoMux(c.handleJingleIQ, c.handleIBB, c.handleRosterPush, c.handleBlockPush, c.handleServicesPush, c.handlePing)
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

func TestDiscoAnswers(t *testing.T) {
	q := func(ns, node string) string {
		attr := ""
		if node != "" {
			attr = ` node="` + node + `"`
		}
		return `<iq xmlns="jabber:client" type="get" id="1" from="bob@example.test/x"><query xmlns="` + ns + `"` + attr + `/></iq>`
	}
	const info, items = "http://jabber.org/protocol/disco#info", "http://jabber.org/protocol/disco#items"
	capsNode := discoCapsNode + "#" + discoCaps().Ver
	for _, tc := range []struct {
		name, iq string
		want     []string
	}{
		{"info", q(info, ""), []string{`type="result"`, `category="client"`, `var="urn:xmpp:jingle:1"`}},
		{"info at our caps node", q(info, capsNode), []string{`type="result"`, `node="` + capsNode + `"`, `category="client"`}},
		{"info at another node", q(info, "urn:example:nothing"), []string{`type="error"`, "item-not-found"}},
		{"info at a stale caps node", q(info, discoCapsNode+"#stale"), []string{`type="error"`, "item-not-found"}},
		{"items", q(items, ""), []string{`type="result"`, items}},
		{"items at a node", q(items, "urn:example:nothing"), []string{`type="error"`, "item-not-found"}},
	} {
		reply := serveMux(t, tc.iq)
		for _, w := range tc.want {
			if !strings.Contains(reply, w) {
				t.Errorf("%s: reply %s lacks %s", tc.name, reply, w)
			}
		}
	}
}
