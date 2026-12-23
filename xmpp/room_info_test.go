package xmpp

import (
	"encoding/xml"
	"slices"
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

// TestRoomInfoReactionRestrictions checks which reactions a room takes is
// read from its restrictions form (XEP-0444 §2.2).
func TestRoomInfoReactionRestrictions(t *testing.T) {
	for _, tc := range []struct {
		name, forms string
		max         int
		allowed     []string
	}{
		{"none", ``, 0, nil},
		{"restricted", `<x xmlns="jabber:x:data" type="result"><field var="FORM_TYPE" type="hidden"><value>urn:xmpp:reactions:0:restrictions</value></field><field var="max_reactions_per_user"><value>1</value></field><field var="allowlist"><value>💘</value><value>❤️</value><value>💜</value></field></x>`, 1, []string{"💘", "❤️", "💜"}},
		{"another form's", `<x xmlns="jabber:x:data" type="result"><field var="FORM_TYPE" type="hidden"><value>http://jabber.org/protocol/muc#roominfo</value></field><field var="max_reactions_per_user"><value>1</value></field></x>`, 0, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var info disco.Info
			raw := `<query xmlns="http://jabber.org/protocol/disco#info"><identity category="conference" type="text" name="Room"/>` + tc.forms + `</query>`
			if err := xml.Unmarshal([]byte(raw), &info); err != nil {
				t.Fatal(err)
			}
			got := roomInfoOf(info)
			if got.MaxReactions != tc.max || !slices.Equal(got.AllowedReactions, tc.allowed) {
				t.Errorf("MaxReactions %d, AllowedReactions %q; want %d, %q", got.MaxReactions, got.AllowedReactions, tc.max, tc.allowed)
			}
		})
	}
}

// TestRoomInfoModeration checks a room saying its moderators can retract
// messages (XEP-0425 §2) is told apart.
func TestRoomInfoModeration(t *testing.T) {
	for feature, want := range map[string]bool{"urn:xmpp:message-moderate:1": true, "urn:xmpp:message-retract:1": false} {
		var info disco.Info
		raw := `<query xmlns="http://jabber.org/protocol/disco#info"><identity category="conference" type="text" name="Room"/><feature var="` + feature + `"/></query>`
		if err := xml.Unmarshal([]byte(raw), &info); err != nil {
			t.Fatal(err)
		}
		if got := roomInfoOf(info).Moderation; got != want {
			t.Errorf("%s: Moderation = %v, want %v", feature, got, want)
		}
	}
}
