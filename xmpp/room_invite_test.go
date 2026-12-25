package xmpp

import "testing"

// TestRoomInviteSender checks an invitation is taken only from whom it can
// come: a mediated one from the room itself, neither from a groupchat
// message.
func TestRoomInviteSender(t *testing.T) {
	const (
		mediated = `<x xmlns='http://jabber.org/protocol/muc#user'><invite from='boss@corp.example/desk'/></x>`
		direct   = `<x xmlns='jabber:x:conference' jid='room@muc.example'/>`
	)
	for _, tc := range []struct {
		name, typ, from, x string
		want               RoomInviteEvent
	}{
		{"mediated", "normal", "room@muc.example", mediated, RoomInviteEvent{Room: "room@muc.example", From: "boss@corp.example", Sender: "room@muc.example", Mediated: true}},
		{"mediated, by someone", "normal", "eve@evil.example/x", mediated, RoomInviteEvent{}},
		{"mediated, in groupchat", "groupchat", "room@muc.example", mediated, RoomInviteEvent{}},
		{"direct", "normal", "bob@example.org/phone", direct, RoomInviteEvent{Room: "room@muc.example", From: "bob@example.org", Sender: "bob@example.org/phone"}},
		{"direct, in groupchat", "groupchat", "other@muc.example/eve", direct, RoomInviteEvent{}},
	} {
		msg := decodeMessageBody(t, `<message xmlns='jabber:client' from='`+tc.from+`' type='`+tc.typ+`'>`+tc.x+`</message>`)
		got, ok := (&Client{}).roomInvite(msg)
		if ok != (tc.want.Room != "") || got != tc.want {
			t.Errorf("%s: invitation = %+v, %v, want %+v", tc.name, got, ok, tc.want)
		}
	}
}
