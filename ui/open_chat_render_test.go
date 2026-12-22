package ui

import (
	"slices"
	"testing"
)

// TestOpenChatReusesSettledRender: enter on the chat the list's cursor
// settled on (which rendered it) doesn't render every message again, and
// shows what a full render would; a chat whose messages changed since is
// rendered again.
func TestOpenChatReusesSettledRender(t *testing.T) {
	m := newMouseSweepBenchModel(3, 40)
	m.setSelectedView(viewChats)
	next, _ := m.Update(chatSwitchSettledMsg{gen: m.chatSwitchGen})
	m = next.(Model)
	m.selectedMsg = 5 // moved since, so enter has a selection to move back
	m.refreshViewportSelection(len(m.currentMessages())-1, 5)
	lines := m.viewportLines

	opened, _ := m.openCurrentChat()
	m = opened.(Model)
	if &m.viewportLines[0] != &lines[0] {
		t.Error("opening the chat rendered every message again")
	}
	reused := slices.Clone(m.viewportLines)
	m.refreshViewport()
	if !slices.Equal(reused, m.viewportLines) {
		t.Error("the reused render differs from a full one")
	}

	m.setSelectedView(viewChats)
	m.accounts[0].Messages[0] = append(m.accounts[0].Messages[0], Message{ID: "new", Author: "bob", Content: "late"})
	lines = m.viewportLines
	opened, _ = m.openCurrentChat()
	m = opened.(Model)
	if &m.viewportLines[0] == &lines[0] {
		t.Error("a chat whose messages changed wasn't rendered again")
	}
}
