package xmpp

import (
	"encoding/xml"
	"strings"
	"testing"

	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/stanza"
)

func TestJMIReasonsRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		build  func(*jmiMessage)
		action JMIAction
		want   string
	}{
		{func(m *jmiMessage) { m.Reject = &jmiReasonElem{ID: "s1", Reason: &JingleReason{Condition: ReasonBusy}} }, JMIReject,
			`<reject xmlns="urn:xmpp:jingle-message:0" id="s1"><reason xmlns="urn:xmpp:jingle:1"><busy></busy></reason></reject>`},
		{func(m *jmiMessage) { m.Retract = &jmiReasonElem{ID: "s1", Reason: &JingleReason{Condition: ReasonCancel}} }, JMIRetract,
			`<retract xmlns="urn:xmpp:jingle-message:0" id="s1"><reason xmlns="urn:xmpp:jingle:1"><cancel></cancel></reason></retract>`},
		{func(m *jmiMessage) { m.Finish = &jmiReasonElem{ID: "s1", Reason: &JingleReason{Condition: ReasonSuccess}} }, JMIFinish,
			`<finish xmlns="urn:xmpp:jingle-message:0" id="s1"><reason xmlns="urn:xmpp:jingle:1"><success></success></reason></finish>`},
	} {
		msg := jmiMessage{Message: stanza.Message{To: jid.MustParse("bob@example.test/phone"), Type: stanza.ChatMessage}, Store: &struct{}{}}
		tc.build(&msg)
		b, err := xml.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), tc.want) {
			t.Errorf("%s: marshaled %s, want %s", tc.action, b, tc.want)
		}
		var body messageBody
		if err := xml.Unmarshal(b, &body); err != nil {
			t.Fatal(err)
		}
		ev, ok := body.jmiEvent()
		if !ok || ev.Action != tc.action || ev.SID != "s1" || ev.Reason == nil {
			t.Fatalf("%s: event %+v", tc.action, ev)
		}
	}
}

func TestJMIWithoutReason(t *testing.T) {
	var body messageBody
	raw := `<message xmlns="jabber:client" type="chat" from="bob@example.test/phone"><retract xmlns="urn:xmpp:jingle-message:0" id="s1"/></message>`
	if err := xml.Unmarshal([]byte(raw), &body); err != nil {
		t.Fatal(err)
	}
	ev, ok := body.jmiEvent()
	if !ok || ev.Action != JMIRetract || ev.Reason != nil {
		t.Fatalf("event %+v", ev)
	}
}
