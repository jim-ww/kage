package xmpp

import "testing"

// TestNoCallInGroupchat: a call is proposed to someone, not to a room.
func TestNoCallInGroupchat(t *testing.T) {
	for typ, want := range map[string]bool{"chat": true, "groupchat": false} {
		msg := decodeMessageBody(t, `<message xmlns='jabber:client' from='room@muc.example/bob' type='`+typ+`'><propose xmlns='urn:xmpp:jingle-message:0' id='s1'><description xmlns='urn:xmpp:jingle:apps:rtp:1' media='audio'/></propose></message>`)
		if _, ok := msg.jmiEvent(); ok != want {
			t.Errorf("%s: call message = %v, want %v", typ, ok, want)
		}
	}
}
