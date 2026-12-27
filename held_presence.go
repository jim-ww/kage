package main

import (
	"github.com/jim-ww/kage/ipc"
	"github.com/jim-ww/kage/ui"
)

// heldPresence is who was online and which rooms we were in when a stream
// broke: resuming it, the server takes that for known (XEP-0198 §5) and
// only tells what changed since.
type heldPresence struct {
	contacts map[string]rosterEntry
	rooms    map[string]roomState
}

// goDark shows every contact offline and every room left while the
// connection is gone, returning what was there for comeBack.
func (s *accountSession) goDark(srv *ipc.Server, accountIdx int) *heldPresence {
	held := &heldPresence{contacts: derefRoster(s.roster.Load()), rooms: map[string]roomState{}}
	for _, addr := range s.roomAddrs() {
		if st, ok := s.room(addr); ok {
			held.rooms[addr] = st
		}
	}
	s.roomsOffline(srv, accountIdx)
	s.forgetPresence(srv, accountIdx)
	return held
}

// comeBack undoes goDark, the stream resumed.
func (s *accountSession) comeBack(srv *ipc.Server, accountIdx int, held *heldPresence) {
	for addr, was := range held.rooms {
		known := s.updateRoom(addr, func(st *roomState) {
			st.joined, st.joinErr = was.joined, was.joinErr
			st.occupants, st.left = was.occupants, was.left
		})
		if known {
			s.broadcastRoomState(srv, accountIdx, addr)
		}
	}

	s.mutateRoster(func(entries map[string]rosterEntry) {
		for contact, was := range held.contacts {
			if e, ok := entries[contact]; ok {
				e.Presence, e.Resources = was.Presence, was.Resources
				entries[contact] = e
			}
		}
	})
	for contact, was := range held.contacts {
		if len(was.Resources) == 0 && was.Presence != ui.PresenceOffline {
			broadcast(srv, ui.PresenceMsg{AccountIdx: accountIdx, From: contact, Presence: was.Presence})
		}
		for _, r := range was.Resources {
			broadcast(srv, ui.PresenceMsg{AccountIdx: accountIdx, From: contact, Presence: r.Presence, Resource: r.Resource})
			if r.Name != "" {
				broadcast(srv, ui.DeviceNameMsg{AccountIdx: accountIdx, From: contact, Resource: r.Resource, Name: r.Name})
			}
		}
	}
}
