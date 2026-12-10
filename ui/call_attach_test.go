package ui

import (
	"strings"
	"testing"
	"time"

	"charm.land/bubbles/v2/list"
	"github.com/charmbracelet/x/ansi"
)

// TestCallBarShownAttachingMidCall: a TUI attaching while a call is up
// shows its call bar from the snapshot, before any live call event.
func TestCallBarShownAttachingMidCall(t *testing.T) {
	m := newTestModelWithSender(nil, nil)
	m.width, m.termHeight = 80, 20
	m.updateSizes()
	acc := Account{Chats: []list.Item{Chat{Address: "bob@example.test"}}, Messages: map[int][]Message{}}
	m = updated(t, m, AccountsSnapshotMsg{
		Accounts:  []Account{acc},
		CallState: &CallStateMsg{Peer: "bob@example.test", SID: "s1", State: "connected", StartedAt: time.Now().Add(-time.Minute)},
	})
	if !m.callBarActive() {
		t.Fatal("no call bar after a snapshot with a call up")
	}
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "📞 bob@example.test · 01:00") {
		t.Errorf("call bar with the call's duration not drawn:\n%s", view)
	}
}

// TestCallDurationTicks: a connected call's duration keeps redrawing on its
// own, with no other event to trigger a render, and only one tick chain runs
// however often "connected" is re-sent.
func TestCallDurationTicks(t *testing.T) {
	m := newTestModelWithSender(nil, nil)
	m.width, m.termHeight = 80, 20
	m.updateSizes()
	next, cmd := m.Update(CallStateMsg{Peer: "bob@example.test", SID: "s1", State: "connected", StartedAt: time.Now().Add(-time.Minute)})
	m = next.(Model)
	if cmd == nil {
		t.Fatal("connecting a call started no tick")
	}
	next, cmd = m.Update(CallStateMsg{Peer: "bob@example.test", SID: "s1", State: "connected", Quality: "fair"})
	m = next.(Model)
	if cmd != nil {
		t.Error("a repeated connected state started a second tick chain")
	}
	next, cmd = m.Update(callTickMsg{sid: "s1"})
	m = next.(Model)
	if cmd == nil {
		t.Error("tick didn't reschedule while connected")
	}
	next, _ = m.Update(CallStateMsg{Peer: "bob@example.test", SID: "s1", State: "ended"})
	m = next.(Model)
	if _, cmd = m.Update(callTickMsg{sid: "s1"}); cmd != nil {
		t.Error("tick rescheduled after the call ended")
	}
}
