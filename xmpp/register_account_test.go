package xmpp

import (
	"encoding/xml"
	"errors"
	"strings"
	"testing"

	"mellium.im/xmpp/stanza"
)

// TestIQReplyError: a changed password's or deleted account's error reply
// is read like any other, an old-style code included (XEP-0086); a result
// is no error.
func TestIQReplyError(t *testing.T) {
	for _, tc := range []struct {
		name, reply string
		want        stanza.Condition
		text        string
	}{
		{"result", `<iq xmlns='jabber:client' type='result' id='1'/>`, "", ""},
		{"condition", `<iq xmlns='jabber:client' type='error' id='1'><error type='cancel'><not-allowed xmlns='urn:ietf:params:xml:ns:xmpp-stanzas'/></error></iq>`, stanza.NotAllowed, ""},
		{"legacy code", `<iq xmlns='jabber:client' type='error' id='1'><error code='406'>Password too weak</error></iq>`, stanza.NotAcceptable, "Password too weak"},
	} {
		err := iqReplyError(xml.NewDecoder(strings.NewReader(tc.reply)))
		if tc.want == "" {
			if err != nil {
				t.Errorf("%s: %v", tc.name, err)
			}
			continue
		}
		var se stanza.Error
		if !errors.As(err, &se) || se.Condition != tc.want || se.Text[""] != tc.text {
			t.Errorf("%s: %#v, want %s %q", tc.name, err, tc.want, tc.text)
		}
	}
}
