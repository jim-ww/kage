package main

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
)

const (
	erin  = "erin@" + fakeDomain
	frank = "frank@" + fakeDomain
)

// knowKeys has erin's OMEMO key and frank's OpenPGP key stored, neither of
// them on the roster.
func (o *onlineAccount) knowKeys(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	if err := o.db.PutOmemoRemoteIdentity(ctx, storage.PutOmemoRemoteIdentityParams{
		AccountJid: fakeUser, Protocol: "v1", PeerJid: erin, DeviceID: 1, IdentityKey: []byte("erin's key"),
	}); err != nil {
		t.Fatal(err)
	}
	if err := o.db.AnnounceOpenPGPKey(ctx, storage.AnnounceOpenPGPKeyParams{AccountJid: fakeUser, Jid: frank, Fingerprint: "F00D"}); err != nil {
		t.Fatal(err)
	}
}

// bookmark has the server list addrs as rooms to join, in our legacy
// bookmarks or the current ones. It returns how many times one other than
// teaRoom was published back.
func (o *onlineAccount) bookmark(legacy bool, addrs ...string) (published *atomic.Int32) {
	published = new(atomic.Int32)
	var native, old strings.Builder
	for _, addr := range addrs {
		fmt.Fprintf(&native, `<item id='%s'><conference xmlns='urn:xmpp:bookmarks:1' autojoin='true'/></item>`, addr)
		fmt.Fprintf(&old, `<conference jid='%s' autojoin='true'/>`, addr)
	}
	if legacy {
		native.Reset()
	} else {
		old.Reset()
	}
	o.srv.answer = func(iq fakeStanza) (string, bool) {
		switch {
		case strings.Contains(iq.Inner, "disco#info") && (iq.To == fakeUser || iq.To == ""):
			return iq.result(`<query xmlns='http://jabber.org/protocol/disco#info'><identity category='pubsub' type='pep'/>` +
				`<feature var='http://jabber.org/protocol/pubsub#publish-options'/></query>`), true
		case iq.Type == "set" && strings.Contains(iq.Inner, "urn:xmpp:bookmarks:1") && !strings.Contains(iq.Inner, teaRoom):
			published.Add(1)
		case iq.Type == "get" && strings.Contains(iq.Inner, "urn:xmpp:bookmarks:1"):
			return iq.result(`<pubsub xmlns='http://jabber.org/protocol/pubsub'><items node='urn:xmpp:bookmarks:1'>` + native.String() + `</items></pubsub>`), true
		case iq.Type == "get" && strings.Contains(iq.Inner, "jabber:iq:private"):
			return iq.result(`<query xmlns='jabber:iq:private'><storage xmlns='storage:bookmarks'>` + old.String() + `</storage></query>`), true
		}
		return "", false
	}
	return published
}

// TestPersonBookmarkedIsNoRoom: a server listing someone we know in our
// bookmarks doesn't make them a room, which would be written to unencrypted.
func TestPersonBookmarkedIsNoRoom(t *testing.T) {
	people := []string{fakeUser, carol, erin, frank}
	for name, legacy := range map[string]bool{"current bookmarks": false, "legacy bookmarks": true} {
		t.Run(name, func(t *testing.T) {
			o := newOnlineAccount(t)
			tuis, events := attachedClient(t)
			o.a.srv = tuis
			o.knowKeys(t)
			published := o.bookmark(legacy, append(people, teaRoom)...)
			s := o.startAs(t, ui.PresenceOnline)

			// Listed last: those before it were seen to.
			eventually(t, comeOnlineWait, "the real room is there", func() bool { return s.isRoom(teaRoom) })
			for _, addr := range people {
				if s.isRoom(addr) {
					t.Errorf("%s became a room", addr)
				}
			}
			if n := published.Load(); n != 0 {
				t.Errorf("%d bookmarks of people were published", n)
			}
			told := map[string]bool{}
			eventually(t, comeOnlineWait, "the user is told of each", func() bool {
				for {
					select {
					case ev := <-events:
						if n, ok := ev.(ui.NoticeMsg); ok {
							told[strings.Fields(n.Text)[0]] = true
						}
					default:
						return told[fakeUser] && told[carol] && told[erin] && told[frank]
					}
				}
			})
			if told[teaRoom] {
				t.Error("the real room was refused")
			}

			for _, addr := range []string{carol, erin} {
				if err := o.a.JoinRoom(0, addr, "me", ""); err == nil || !strings.Contains(err.Error(), "is a person") {
					t.Errorf("joining %s: %v, want it refused", addr, err)
				}
			}
		})
	}
}

// TestPersonStoredAsRoomIsNoRoom: someone taken for a room before is a
// contact again at startup, whatever the server says of the bookmarks.
func TestPersonStoredAsRoomIsNoRoom(t *testing.T) {
	o := newOnlineAccount(t)
	o.knowKeys(t)
	ctx := context.Background()
	if err := o.db.UpsertRoster(ctx, storage.UpsertRosterParams{AccountJid: fakeUser, Jid: carol, Subs: "both"}); err != nil {
		t.Fatal(err)
	}
	for _, addr := range []string{carol, erin, teaRoom} {
		if err := o.db.UpsertRoom(ctx, storage.UpsertRoomParams{AccountJid: fakeUser, Jid: addr, Nick: "me", Bookmarked: true}); err != nil {
			t.Fatal(err)
		}
	}
	s, acct, err := connectAccountLocal(ctx, o.account, o.db, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.isRoom(carol) || s.isRoom(erin) || !s.isRoom(teaRoom) {
		t.Errorf("rooms are %q, want only %s", s.roomAddrs(), teaRoom)
	}
	shown := map[string]bool{}
	for _, c := range acct.Chats {
		shown[c.Address] = c.Room
	}
	if room, ok := shown[carol]; !ok || room {
		t.Errorf("carol's chat: shown %v, as a room %v; want a contact's", ok, room)
	}
}
