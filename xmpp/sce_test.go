package xmpp

import (
	"encoding/xml"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestEnvelopeRoundTrip(t *testing.T) {
	sealed, err := SealEnvelope(EnvelopeContent{Body: "hi <there> & you"}, "romeo@montague.lit/phone", "juliet@capulet.lit")
	if err != nil {
		t.Fatal(err)
	}
	var e envelopeElem
	if err := xml.Unmarshal(sealed, &e); err != nil {
		t.Fatal(err)
	}
	if e.From == nil || e.From.JID != "romeo@montague.lit" || e.To == nil || e.To.JID != "juliet@capulet.lit" {
		t.Errorf("affixes from %+v, to %+v; want the bare JIDs", e.From, e.To)
	}
	got, err := OpenEnvelope(sealed, EnvelopeCheck{From: "romeo@montague.lit/phone", To: "juliet@capulet.lit/laptop"})
	if err != nil {
		t.Fatal(err)
	}
	if got != (EnvelopeContent{Body: "hi <there> & you"}) {
		t.Errorf("content = %+v", got)
	}
}

func TestEnvelopePadding(t *testing.T) {
	for _, body := range []string{"x", strings.Repeat("x", 500)} {
		for range 20 {
			sealed, err := SealEnvelope(EnvelopeContent{Body: body}, "a@b", "c@d")
			if err != nil {
				t.Fatal(err)
			}
			var e envelopeElem
			if err := xml.Unmarshal(sealed, &e); err != nil {
				t.Fatal(err)
			}
			least := max(rpadMin-len(body), 0)
			if n := len(e.Rpad); n < least || n > least+rpadExtra {
				t.Errorf("rpad for a %d byte body is %d long", len(body), n)
			}
		}
	}
}

func TestEnvelopeEmpty(t *testing.T) {
	sealed, _ := SealEnvelope(EnvelopeContent{}, "a@b", "c@d")
	got, err := OpenEnvelope(sealed, EnvelopeCheck{From: "a@b", To: "c@d"})
	if err != nil || got != (EnvelopeContent{}) {
		t.Errorf("OpenEnvelope = %+v, %v; want empty", got, err)
	}
}

func TestEnvelopeRejected(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	check := EnvelopeCheck{From: "romeo@montague.lit", To: "juliet@capulet.lit", SentAt: now}
	room := EnvelopeCheck{From: "romeo@montague.lit", To: "room@muc.lit", Groupchat: true, SentAt: now}
	content := `<content><body xmlns="jabber:client">hi</body></content><rpad>x</rpad>`
	for _, tc := range []struct {
		name, payload string
		check         EnvelopeCheck
	}{
		{"plain text", "hi", check},
		{"other element", `<message xmlns="jabber:client"><body>hi</body></message>`, check},
		{"unclosed", `<envelope xmlns="urn:xmpp:sce:1">` + content, check},
		{"trailing element", `<envelope xmlns="urn:xmpp:sce:1">` + content + `</envelope><x/>`, check},
		{"other sender", `<envelope xmlns="urn:xmpp:sce:1">` + content + `<from jid="mallory@evil.lit"/></envelope>`, check},
		{"other recipient", `<envelope xmlns="urn:xmpp:sce:1">` + content + `<to jid="nurse@capulet.lit"/></envelope>`, check},
		{"private made public", `<envelope xmlns="urn:xmpp:sce:1">` + content + `<from jid="romeo@montague.lit"/></envelope>`, room},
		{"public made private", `<envelope xmlns="urn:xmpp:sce:1">` + content + `<to jid="room@muc.lit"/></envelope>`, check},
		{"old", `<envelope xmlns="urn:xmpp:sce:1">` + content + `<time stamp="2025-01-02T03:04:05Z"/></envelope>`, check},
		{"bad time", `<envelope xmlns="urn:xmpp:sce:1">` + content + `<time stamp="yesterday"/></envelope>`, check},
	} {
		if got, err := OpenEnvelope([]byte(tc.payload), tc.check); err == nil {
			t.Errorf("%s: OpenEnvelope = %+v, want an error", tc.name, got)
		}
	}
}

func TestEnvelopeAccepted(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	content := `<content><body xmlns="jabber:client">hi</body><store xmlns="urn:xmpp:hints"/></content><rpad>` + strings.Repeat("p", 5000) + `</rpad>`
	for _, tc := range []struct {
		name, payload string
		check         EnvelopeCheck
	}{
		{"no affixes", `<envelope xmlns="urn:xmpp:sce:1">` + content + `</envelope>`, EnvelopeCheck{From: "a@b", To: "c@d", SentAt: now}},
		{"room", `<envelope xmlns="urn:xmpp:sce:1">` + content + `<to jid="room@muc.lit"/><from jid="a@b"/></envelope>`, EnvelopeCheck{From: "a@b/x", To: "room@muc.lit", Groupchat: true, SentAt: now}},
		{"time close", `<envelope xmlns="urn:xmpp:sce:1">` + content + `<time stamp="2026-01-02T03:14:05.123Z"/></envelope>`, EnvelopeCheck{From: "a@b", To: "c@d", SentAt: now}},
		{"trailing space", `<envelope xmlns="urn:xmpp:sce:1">` + content + "</envelope>\n", EnvelopeCheck{From: "a@b", To: "c@d", SentAt: now}},
	} {
		if got, err := OpenEnvelope([]byte(tc.payload), tc.check); err != nil || got.Body != "hi" {
			t.Errorf("%s: OpenEnvelope = %+v, %v; want hi", tc.name, got, err)
		}
	}
}

// TestEnvelopeReplyAndCorrection checks a reply's and a correction's
// elements travel in the envelope, the reply's quote marked as fallback
// and left out when read (XEP-0420 §7).
func TestEnvelopeReplyAndCorrection(t *testing.T) {
	quote := "> what’s up\n"
	want := EnvelopeContent{Body: quote + "not much", ReplyToID: "m1", ReplyTo: "juliet@capulet.lit", ReplyFallback: utf8.RuneCountInString(quote), ReplaceID: "m2"}
	sealed, err := SealEnvelope(want, "romeo@montague.lit", "juliet@capulet.lit")
	if err != nil {
		t.Fatal(err)
	}
	got, err := OpenEnvelope(sealed, EnvelopeCheck{From: "romeo@montague.lit", To: "juliet@capulet.lit"})
	if err != nil {
		t.Fatal(err)
	}
	want.Body, want.ReplyFallback = "not much", 0
	if got != want {
		t.Errorf("content = %+v, want %+v", got, want)
	}
}

// TestEnvelopeOptOut checks an opt-out, as XEP-0384 §5.7's example has
// it, is read with its reason.
func TestEnvelopeOptOut(t *testing.T) {
	payload := `<envelope xmlns='urn:xmpp:sce:1'>
  <content>
    <opt-out xmlns='urn:xmpp:omemo:2'>
      <reason>
        Sorry, but for compliance reasons I need a permanent,
        server-side, record of our conversation.
      </reason>
    </opt-out>
  </content>
</envelope>`
	got, err := OpenEnvelope([]byte(payload), EnvelopeCheck{From: "a@b", To: "c@d"})
	if err != nil {
		t.Fatal(err)
	}
	want := "Sorry, but for compliance reasons I need a permanent, server-side, record of our conversation."
	if !got.OptOut || got.OptOutReason != want || got.Body != "" {
		t.Errorf("content = %+v, want an opt-out for %q", got, want)
	}
	sealed, err := SealEnvelope(EnvelopeContent{OptOut: true}, "a@b", "c@d")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := OpenEnvelope(sealed, EnvelopeCheck{From: "a@b", To: "c@d"}); err != nil || !got.OptOut || got.OptOutReason != "" {
		t.Errorf("reasonless opt-out read as %+v, %v", got, err)
	}
}
