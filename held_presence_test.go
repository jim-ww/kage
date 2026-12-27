package main

import (
	"context"
	"maps"
	"slices"
	"testing"

	"github.com/jim-ww/kage/ui"
)

const teaRoom = "tea@rooms." + fakeDomain

// enterRoom has the account in teaRoom as "me", with carol there too.
func (o *onlineAccount) enterRoom(t *testing.T, s *accountSession) {
	t.Helper()
	o.encrypt(t, teaRoom, "none")
	s.putRoom(teaRoom, "", "me", "", false)
	occupant := func(nick, status string) {
		o.srv.push(`<presence from='` + teaRoom + `/` + nick + `' to='` + fakeUser + `/kage'><x xmlns='http://jabber.org/protocol/muc#user'>` +
			`<item affiliation='member' role='participant'/>` + status + `</x></presence>`)
	}
	occupant("carol", "")
	occupant("me", `<status code='110'/>`)
	eventually(t, comeOnlineWait, "we're in the room", func() bool { st, _ := s.room(teaRoom); return st.joined })
}

// shownPresence is what a TUI shows of who's there, from what it's told.
type shownPresence struct {
	events  chan any
	devices map[string]ui.Presence // by full JID
	names   map[string]string      // the devices', forgotten as they leave
	joined  bool
	nicks   []string
}

func (p *shownPresence) update() {
	for {
		select {
		case ev := <-p.events:
			switch ev := ev.(type) {
			case ui.PresenceMsg:
				device := ev.From + "/" + ev.Resource
				p.devices[device] = ev.Presence
				if ev.Presence == ui.PresenceOffline {
					delete(p.devices, device)
					delete(p.names, device)
				}
			case ui.DeviceNameMsg:
				p.names[ev.From+"/"+ev.Resource] = ev.Name
			case ui.RoomStateMsg:
				p.joined, p.nicks = ev.Joined, nil
				for _, o := range ev.Occupants {
					p.nicks = append(p.nicks, o.Nick)
				}
				slices.Sort(p.nicks)
			}
		default:
			return
		}
	}
}

// TestResumedAfterFailedTries: contacts and rooms, shown gone while the
// connection can't be had back, are there again once the stream is resumed,
// nothing asked of the server for it; on a new stream it tells anew.
func TestResumedAfterFailedTries(t *testing.T) {
	for name, managed := range map[string]bool{"resumed": true, "new stream": false} {
		t.Run(name, func(t *testing.T) {
			o := newOnlineAccount(t)
			o.srv.managed = managed
			tuis, events := attachedClient(t)
			o.a.srv = tuis
			s := o.startAs(t, ui.PresenceOnline)
			o.enterRoom(t, s)
			for _, from := range []string{carol + "/phone", dave} {
				o.srv.push(`<presence from='` + from + `' to='` + fakeUser + `'><show>away</show></presence>`)
			}
			roster := func() map[string]rosterEntry { return derefRoster(s.roster.Load()) }
			eventually(t, comeOnlineWait, "the contacts are away", func() bool {
				return len(roster()[carol].Resources) == 1 && roster()[dave].Presence == ui.PresenceAway
			})
			s.mutateRoster(func(entries map[string]rosterEntry) {
				entries[carol] = rosterEntry{Subs: "both", Presence: ui.PresenceAway, Resources: []ui.ResourcePresence{{Resource: "phone", Presence: ui.PresenceAway, Name: "Dino"}}}
			})
			roomBefore, _ := s.room(teaRoom)
			before := o.srv.toldStatuses()

			shown := &shownPresence{events: events, devices: map[string]ui.Presence{carol + "/phone": ui.PresenceAway, dave + "/": ui.PresenceAway}, names: map[string]string{carol + "/phone": "Dino"}}
			o.loseConnection(t, s)
			eventually(t, comeOnlineWait, "everyone is shown gone", func() bool {
				st, _ := s.room(teaRoom)
				return !st.joined && roster()[dave].Presence == ui.PresenceOffline
			})
			if e := roster()[carol]; e.Presence != ui.PresenceOffline || len(e.Resources) != 0 {
				t.Errorf("carol is still %+v", e)
			}
			if _, err := o.a.send(context.Background(), 0, teaRoom, "to the room", ui.SendOptions{LocalID: "room"}); err != ui.ErrQueued {
				t.Fatalf("sending to the room meanwhile: %v, want it queued", err)
			}
			o.awaitOnline(t)
			o.handlesEvents(t, "back")
			if got := s.client.Load().Resumed(); got != managed {
				t.Fatalf("resumed: %v, want %v", got, managed)
			}
			if !managed {
				if e := roster()[carol]; e.Presence != ui.PresenceOffline {
					t.Errorf("carol is %+v, the new stream's server not having said so", e)
				}
				return
			}

			o.awaitMessage(t, teaRoom, "to the room")
			after, _ := s.room(teaRoom)
			if !after.joined || !maps.Equal(after.occupants, roomBefore.occupants) || !maps.Equal(after.left, roomBefore.left) {
				t.Errorf("the room is %+v, want %+v", after, roomBefore)
			}
			if got := roster()[dave]; got.Presence != ui.PresenceAway {
				t.Errorf("dave is %+v, want away", got)
			}
			wantDevices := []ui.ResourcePresence{{Resource: "phone", Presence: ui.PresenceAway, Name: "Dino"}}
			if got := roster()[carol]; got.Presence != ui.PresenceAway || !slices.Equal(got.Resources, wantDevices) {
				t.Errorf("carol is %+v, want %+v", got, wantDevices)
			}
			if got := o.srv.toldStatuses(); !slices.Equal(got, before) {
				t.Errorf("the server was sent %q, had %q", got, before)
			}
			eventually(t, comeOnlineWait, "the TUI shows them again", func() bool {
				shown.update()
				return shown.joined && slices.Equal(shown.nicks, []string{"carol", "me"}) &&
					maps.Equal(shown.devices, map[string]ui.Presence{carol + "/phone": ui.PresenceAway, dave + "/": ui.PresenceAway}) &&
					maps.Equal(shown.names, map[string]string{carol + "/phone": "Dino"})
			})
		})
	}
}

// TestRoomLeftWhileAwayStaysLeft: a room or contact gone from the account
// while the connection was isn't brought back by resuming.
func TestRoomLeftWhileAwayStaysLeft(t *testing.T) {
	s := &accountSession{}
	s.roster.Store(&map[string]rosterEntry{carol: {Presence: ui.PresenceOnline}, dave: {Presence: ui.PresenceOnline}})
	s.putRoom(teaRoom, "", "me", "", false)
	held := s.goDark(nil, 0)
	s.rooms.mu.Lock()
	delete(s.rooms.rooms, teaRoom)
	s.rooms.mu.Unlock()
	s.mutateRoster(func(entries map[string]rosterEntry) { delete(entries, dave) })
	s.comeBack(nil, 0, held)
	if s.isRoom(teaRoom) {
		t.Error("the room is back")
	}
	if roster := derefRoster(s.roster.Load()); len(roster) != 1 || roster[carol].Presence != ui.PresenceOnline {
		t.Errorf("roster %+v, want carol only, online", roster)
	}
}
