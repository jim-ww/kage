package xmpp

import (
	"encoding/xml"
	"strings"
	"testing"
)

func TestJingleReasonRoundTrip(t *testing.T) {
	in := JingleIQ{Action: JingleActionSessionTerminate, SID: "s1", Reason: &JingleReason{Condition: ReasonBusy, Text: "on another call"}}
	b, err := xml.Marshal(jingleStanza{Jingle: in})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `<reason><busy></busy><text>on another call</text></reason>`) {
		t.Errorf("marshaled %s", b)
	}
	var out jingleStanza
	if err := xml.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if out.Jingle.Reason == nil || *out.Jingle.Reason != *in.Reason {
		t.Errorf("round trip = %+v, want %+v", out.Jingle.Reason, in.Reason)
	}
}

func TestJingleReasonDecode(t *testing.T) {
	for raw, want := range map[string]JingleReason{
		`<reason xmlns="urn:xmpp:jingle:1"><gone/></reason>`:                                                    {Condition: ReasonGone},
		`<reason xmlns="urn:xmpp:jingle:1"><text>bye</text><security-error/></reason>`:                          {Condition: ReasonSecurityError, Text: "bye"},
		`<reason xmlns="urn:xmpp:jingle:1"><failed-application/><x xmlns="urn:example:app"/></reason>`:          {Condition: ReasonFailedApplication},
		`<reason xmlns="urn:xmpp:jingle:1"><x xmlns="urn:example:app"/><general-error/></reason>`:               {Condition: ReasonGeneralError},
		`<reason xmlns="urn:xmpp:jingle:1"><unsupported-transports/><text xml:lang="en"> nope </text></reason>`: {Condition: ReasonUnsupportedTransports, Text: "nope"},
	} {
		var got JingleReason
		if err := xml.Unmarshal([]byte(raw), &got); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if got != want {
			t.Errorf("%s: %+v, want %+v", raw, got, want)
		}
	}
}
