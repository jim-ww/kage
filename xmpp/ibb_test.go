package xmpp

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"strings"
	"testing"

	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/stanza"
)

const ibbPeer = "peer@example.test/phone"

// serveIBB runs handleIBB on payload from ibbPeer, returning what it wrote
// back.
func serveIBB(t *testing.T, c *Client, payload string) string {
	t.Helper()
	dec := xml.NewDecoder(strings.NewReader(payload))
	tok, err := dec.Token()
	if err != nil {
		t.Fatal(err)
	}
	start := tok.(xml.StartElement)
	var out bytes.Buffer
	enc := xml.NewEncoder(&out)
	iq := stanza.IQ{ID: "1", Type: stanza.SetIQ, From: jid.MustParse(ibbPeer)}
	if err := c.handleIBB(iq, iqStream{dec, enc}, &start); err != nil {
		t.Fatal(err)
	}
	if err := enc.Flush(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func ibbData(seq int, data string) string {
	return fmt.Sprintf(`<data xmlns="http://jabber.org/protocol/ibb" seq="%d" sid="s1">%s</data>`, seq, data)
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func wantResult(t *testing.T, reply string) {
	t.Helper()
	if !strings.Contains(reply, `type="result"`) {
		t.Errorf("reply = %s, want a result", reply)
	}
}

func wantError(t *testing.T, reply, cond string) {
	t.Helper()
	if !strings.Contains(reply, `type="error"`) || !strings.Contains(reply, cond) {
		t.Errorf("reply = %s, want a %s error", reply, cond)
	}
}

const ibbOpen = `<open xmlns="http://jabber.org/protocol/ibb" block-size="4" sid="s1" stanza="iq"/>`

// TestIBBReceive: an expected stream is taken block by block in order until
// it's closed.
func TestIBBReceive(t *testing.T) {
	c := &Client{}
	var got bytes.Buffer
	done := c.AcceptIBB(ibbPeer, "s1", 4, &got)
	wantResult(t, serveIBB(t, c, ibbOpen))
	wantResult(t, serveIBB(t, c, ibbData(0, b64("abcd"))))
	wantResult(t, serveIBB(t, c, ibbData(1, b64("ef"))))
	wantResult(t, serveIBB(t, c, `<close xmlns="http://jabber.org/protocol/ibb" sid="s1"/>`))
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got.String() != "abcdef" {
		t.Errorf("got %q", got.String())
	}
	wantError(t, serveIBB(t, c, ibbData(2, b64("g"))), "item-not-found")
}

// TestIBBRefusesUnexpected: a stream nobody expects isn't opened, nor one
// of bigger blocks than agreed.
func TestIBBRefusesUnexpected(t *testing.T) {
	c := &Client{}
	wantError(t, serveIBB(t, c, ibbOpen), "not-acceptable")
	c.AcceptIBB(ibbPeer, "s1", 2, &bytes.Buffer{})
	wantError(t, serveIBB(t, c, ibbOpen), "resource-constraint")
	wantError(t, serveIBB(t, c, `<open xmlns="http://jabber.org/protocol/ibb" block-size="2" sid="s1" stanza="message"/>`), "not-acceptable")
	wantError(t, serveIBB(t, c, ibbData(0, b64("ab"))), "item-not-found")
}

// TestIBBBreaks: a block out of sequence, too big, or not strictly base64
// breaks the stream (XEP-0047 §4, §6).
func TestIBBBreaks(t *testing.T) {
	for name, tc := range map[string]struct{ data, cond string }{
		"out of sequence": {ibbData(1, b64("ab")), "unexpected-request"},
		"too big":         {ibbData(0, b64("abcde")), "bad-request"},
		"line break":      {ibbData(0, "YW\nJj"), "bad-request"},
		"inner padding":   {ibbData(0, "YQ==YQ=="), "bad-request"},
		"bad alphabet":    {ibbData(0, "YW*j"), "bad-request"},
	} {
		t.Run(name, func(t *testing.T) {
			c := &Client{}
			done := c.AcceptIBB(ibbPeer, "s1", 4, &bytes.Buffer{})
			wantResult(t, serveIBB(t, c, ibbOpen))
			wantError(t, serveIBB(t, c, tc.data), tc.cond)
			if err := <-done; err == nil {
				t.Error("stream not broken")
			}
		})
	}
}

// TestIBBSeqWraps: after 65535 the sequence starts over at 0.
func TestIBBSeqWraps(t *testing.T) {
	c := &Client{}
	c.AcceptIBB(ibbPeer, "s1", 4, &bytes.Buffer{})
	wantResult(t, serveIBB(t, c, ibbOpen))
	c.ibbIn[ibbKey{ibbPeer, "s1"}].seq = 65535
	wantResult(t, serveIBB(t, c, ibbData(65535, b64("a"))))
	wantResult(t, serveIBB(t, c, ibbData(0, b64("b"))))
}
