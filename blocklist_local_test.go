package main

import (
	"testing"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/xmpp"
)

// TestBlockedLocallyDropsContactEvents: what a contact blocked in kage
// sends is dropped, but not room traffic, our own carbons, or others'.
func TestBlockedLocallyDropsContactEvents(t *testing.T) {
	localBlocks.flag("me@example.test", "spam@example.test", true)
	defer localBlocks.flag("me@example.test", "spam@example.test", false)
	s := &accountSession{account: config.Account{JID: "me@example.test"}}
	for _, tc := range []struct {
		name string
		ev   xmpp.Event
		want bool
	}{
		{"message", xmpp.MessageEvent{From: "spam@example.test/phone", Body: "hi"}, true},
		{"chat state", xmpp.ChatStateEvent{From: "spam@example.test/phone"}, true},
		{"receipt", xmpp.MessageDeliveredEvent{From: "spam@example.test/phone"}, true},
		{"subscription request", xmpp.SubscriptionRequestEvent{From: "spam@example.test"}, true},
		{"call", xmpp.JingleMessageEvent{From: "spam@example.test/phone"}, true},
		{"room invite", xmpp.RoomInviteEvent{From: "spam@example.test"}, true},
		{"room invite in another's name", xmpp.RoomInviteEvent{From: "friend@example.test", Sender: "spam@example.test", Mediated: true}, true},
		{"our carbon to them", xmpp.MessageEvent{From: "me@example.test/laptop", To: "spam@example.test", Outgoing: true}, false},
		{"room message", xmpp.MessageEvent{From: "spam@example.test/nick", Groupchat: true}, false},
		{"someone else", xmpp.MessageEvent{From: "friend@example.test/phone", Body: "hi"}, false},
		{"presence", xmpp.PresenceEvent{From: "spam@example.test/phone"}, false},
	} {
		if got := s.blockedLocally(tc.ev); got != tc.want {
			t.Errorf("%s: blockedLocally = %v, want %v", tc.name, got, tc.want)
		}
	}
}
