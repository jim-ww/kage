package xmpp

import (
	"encoding/xml"
	"testing"
	"time"

	"mellium.im/xmpp/disco"
)

// TestRoomInfoRetractMaxAge checks a room's retraction time limit is read
// from its disco#info form (XEP-0424 §2), and only from that form.
func TestRoomInfoRetractMaxAge(t *testing.T) {
	for _, tc := range []struct {
		name, forms string
		want        time.Duration
	}{
		{"none", ``, 0},
		{"limit", `<x xmlns="jabber:x:data" type="result"><field var="FORM_TYPE" type="hidden"><value>urn:xmpp:message-retract:1</value></field><field var="max-age"><value>3600</value></field></x>`, time.Hour},
		{"another form's", `<x xmlns="jabber:x:data" type="result"><field var="FORM_TYPE" type="hidden"><value>http://jabber.org/protocol/muc#roominfo</value></field><field var="max-age"><value>60</value></field></x>`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var info disco.Info
			raw := `<query xmlns="http://jabber.org/protocol/disco#info"><identity category="conference" type="text" name="Room"/>` + tc.forms + `</query>`
			if err := xml.Unmarshal([]byte(raw), &info); err != nil {
				t.Fatal(err)
			}
			if got := roomInfoOf(info).RetractMaxAge; got != tc.want {
				t.Errorf("RetractMaxAge = %v, want %v", got, tc.want)
			}
		})
	}
}
