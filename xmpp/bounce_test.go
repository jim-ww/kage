package xmpp

import (
	"encoding/xml"
	"testing"

	"mellium.im/xmpp/stanza"
)

// ejabberdBounce is how ejabberd bounces a chat state we sent to an
// unreachable contact: from them, type error, our own <composing/> still
// inside.
const ejabberdBounce = `<message xmlns="jabber:client" type="error" from="bob@example.org" to="alice@example.org/kage" id="cs1">
  <composing xmlns="http://jabber.org/protocol/chatstates"/>
  <body>our own text</body>
  <error type="cancel"><service-unavailable xmlns="urn:ietf:params:xml:ns:xmpp-stanzas"/>
    <text xmlns="urn:ietf:params:xml:ns:xmpp-stanzas">User session not found</text></error>
</message>`

func TestErrorBounceDecodes(t *testing.T) {
	var msg messageBody
	if err := xml.Unmarshal([]byte(ejabberdBounce), &msg); err != nil {
		t.Fatal(err)
	}
	if msg.Type != stanza.ErrorMessage || msg.ID != "cs1" {
		t.Fatalf("type %q id %q", msg.Type, msg.ID)
	}
	// What the bounce check in handleStanza exists for: the payload reads
	// like a chat state, so it must be caught before chatState() looks.
	if _, ok := msg.chatState(); !ok {
		t.Fatal("fixture should carry a chat state")
	}
	if got := bounceReason(msg.Error); got != "service unavailable: User session not found" {
		t.Fatalf("reason %q", got)
	}
}

func TestBounceReasonFallbacks(t *testing.T) {
	if got := bounceReason(nil); got != "undeliverable" {
		t.Fatalf("nil error: %q", got)
	}
	if got := bounceReason(&stanzaError{Error: stanza.Error{Condition: stanza.RemoteServerNotFound}}); got != "remote server not found" {
		t.Fatalf("condition only: %q", got)
	}
}

// TestBlockedBounce: a message to someone we blocked comes back with the
// blocking condition beside the stanza one (XEP-0191 §3.5).
func TestBlockedBounce(t *testing.T) {
	const bounce = `<message xmlns="jabber:client" type="error" from="bob@example.org" id="m1">
  <error type="cancel"><not-acceptable xmlns="urn:ietf:params:xml:ns:xmpp-stanzas"/><blocked xmlns="urn:xmpp:blocking:errors"/></error>
</message>`
	var msg messageBody
	if err := xml.Unmarshal([]byte(bounce), &msg); err != nil {
		t.Fatal(err)
	}
	if msg.Error == nil || msg.Error.Condition != stanza.NotAcceptable || !msg.Error.Blocked {
		t.Fatalf("error %+v", msg.Error)
	}
	if got := bounceReason(msg.Error); got != "you blocked them" {
		t.Fatalf("reason %q", got)
	}
}

// TestLegacyErrorCode: an error with only a code (XEP-0086) gets its
// condition, and its text.
func TestLegacyErrorCode(t *testing.T) {
	var iq registerIQ
	const reply = `<iq xmlns="jabber:client" type="error" id="r1"><error code="409">Username Not Available</error></iq>`
	if err := xml.Unmarshal([]byte(reply), &iq); err != nil {
		t.Fatal(err)
	}
	if iq.Err == nil || iq.Err.Condition != stanza.Conflict || iq.Err.Text[""] != "Username Not Available" {
		t.Fatalf("error %+v", iq.Err)
	}
	const modern = `<error code="409" type="cancel"><not-allowed xmlns="urn:ietf:params:xml:ns:xmpp-stanzas"/></error>`
	var e stanzaError
	if err := xml.Unmarshal([]byte(modern), &e); err != nil {
		t.Fatal(err)
	}
	if e.Condition != stanza.NotAllowed || len(e.Text) != 0 {
		t.Fatalf("a defined condition overridden: %+v", e)
	}
}
