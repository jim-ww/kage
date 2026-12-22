package ui

import (
	"testing"

	"charm.land/bubbles/v2/list"
)

// TestDeviceHoverPopupHiddenUnderModal checks a chat row's devices popup
// isn't drawn while a menu, screen or prompt is open: it's laid over the
// whole frame, so it would cover them.
func TestDeviceHoverPopupHiddenUnderModal(t *testing.T) {
	m := updated(t, newTestModel(nil), AccountsSnapshotMsg{Accounts: []Account{{
		Name:  "me@example.com",
		Chats: []list.Item{Chat{Address: "bob@example.com", Name: "Bob", Presence: PresenceOnline}},
	}}})
	m.termHeight = 24
	m.updateSizes()
	m.render()
	id := zoneChatItem(0)
	m.hover.id, m.hover.devicesID = id, id
	if _, _, _, ok := m.renderDeviceHoverPopup(); !ok {
		t.Fatal("no devices popup for the hovered chat")
	}
	m.chats.Select(0)
	m.openContextMenu("Bob", m.chatItemContextMenuItems(0))
	if _, _, _, ok := m.renderDeviceHoverPopup(); ok {
		t.Error("devices popup drawn over the open chat menu")
	}
}
