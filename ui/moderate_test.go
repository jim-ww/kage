package ui

import (
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// fakeModerator records the messages it's asked to remove.
type fakeModerator struct {
	fakeRoomDaemon
	removed []string
}

func (f *fakeModerator) ModerateMessage(accountIdx int, room, id string) tea.Msg {
	f.removed = append(f.removed, room+" "+id)
	return MessageModeratedMsg{AccountIdx: accountIdx, Room: room, ID: id}
}

// TestModerateMessage checks someone else's message in a room is offered
// for removal for everyone only to a moderator of a room that supports it
// (XEP-0425), and removing it asks the daemon after a confirmation.
func TestModerateMessage(t *testing.T) {
	for _, tc := range []struct {
		name             string
		role             string
		moderation, mine bool
		want             bool
	}{
		{"moderator", "moderator", true, false, true},
		{"participant", "participant", true, false, false},
		{"room without it", "moderator", false, false, false},
		{"own message", "moderator", true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &fakeModerator{}
			m := roomModel(t, d)
			chat := m.accounts[0].Chats[0].(Chat)
			chat.Moderation = tc.moderation
			chat.Occupants = []Occupant{{Nick: "bob", Role: "participant"}, {Nick: "me", Role: tc.role}}
			m.accounts[0].Chats[0] = chat
			m.chats.SetItems(m.accounts[0].Chats)
			m.chats.Select(0)
			m.accounts[0].Messages[0] = []Message{{ID: "a", Author: "bob", Content: "spam", IsMe: tc.mine}}
			m.selectedMsg = 0

			labels := []string{}
			for _, it := range m.messageContextMenuItems(0) {
				labels = append(labels, it.label)
			}
			if got := slices.Contains(labels, "Remove for everyone"); got != tc.want {
				t.Fatalf("menu %q offers removal: %v, want %v", labels, got, tc.want)
			}
			if !tc.want {
				return
			}
			m.actionModerateMessage()
			m = pressAndDeliver(t, m, letter('y'))
			if !slices.Equal(d.removed, []string{testRoomAddr + " a"}) {
				t.Errorf("removed = %v", d.removed)
			}
		})
	}
}
