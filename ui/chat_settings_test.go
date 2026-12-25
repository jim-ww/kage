package ui

import (
	"strings"
	"testing"
)

// chatSettingsRow is what label on the selected chat's settings runs.
func chatSettingsRow(t *testing.T, m *Model, label string) func(*Model) Cmd {
	t.Helper()
	chat, ok := m.currentChat()
	if !ok {
		t.Fatal("no chat selected")
	}
	for _, s := range m.chatSettings(chat) {
		for _, r := range s.rows {
			if r.label == label && r.run != nil {
				return r.run
			}
		}
	}
	t.Fatalf("chat settings have no %q", label)
	return nil
}

func chatSettingsModel(t *testing.T) Model {
	t.Helper()
	m := newTestModelWithManyMessages(3)
	m.accounts[0].Chats = []Chat{{Name: "Bob", Address: "bob@example.test"}, {Name: "Carol", Address: "carol@example.test"}}
	m.chats.SetItems(chatItems(m.accounts[0].Chats))
	m.chats.Select(0)
	m.width, m.termHeight = 100, 30
	m.updateSizes()
	return m
}

// The chat bar's gear, the chat menu and the info screen all reach the
// chat's settings.
func TestChatSettingsOpen(t *testing.T) {
	m := chatSettingsModel(t)
	next, _ := clickZone(t, m, zoneChatSettingsButton)
	if modalTitle(next) != "Bob · Settings" {
		t.Errorf("gear opened %q, want Bob's settings", modalTitle(next))
	}

	m.selectedView = viewChats
	next = press(t, m, evText("m"))
	next = press(t, next, evText("s"))
	if modalTitle(next) != "Bob · Settings" {
		t.Errorf("chat menu's s opened %q, want Bob's settings", modalTitle(next))
	}

	m.actionChatInfo()
	next = press(t, m, evText("s"))
	if modalTitle(next) != "Bob · Settings" {
		t.Errorf("info screen's s opened %q, want Bob's settings", modalTitle(next))
	}
	if next = press(t, next, evKey("esc")); modalTitle(next) != "Bob" {
		t.Errorf("esc from the settings left %q, want the info screen back", modalTitle(next))
	}
}

// The screen shows what's set now, and follows a change made from it.
func TestChatSettingsShowWhatsSet(t *testing.T) {
	m := chatSettingsModel(t)
	m.actionChatSettings()
	view := plainText(m.modals.View())
	for _, want := range []string{"Notifications", "on", "Pinned to the top", "no", "omemo-v1 (default)", "Block contact"} {
		if !strings.Contains(view, want) {
			t.Errorf("settings lack %q:\n%s", want, view)
		}
	}
	m.accounts[0].Chats[0].Muted = true
	m.chats.SetItems(chatItems(m.accounts[0].Chats))
	m = updated(t, m, noticeClearMsg{})
	if view := plainText(m.modals.View()); !strings.Contains(view, "muted") {
		t.Errorf("settings don't follow the mute:\n%s", view)
	}
}

// Its rows act on the selected chat: once that's another, the screen
// closes rather than act on the wrong one.
func TestChatSettingsCloseWhenTheChatChanges(t *testing.T) {
	m := chatSettingsModel(t)
	m.actionChatSettings()
	m.chats.Select(1)
	m = updated(t, m, noticeClearMsg{})
	if m.modals.Find(chatSettingsModalID) != nil {
		t.Error("the settings stayed open for another chat")
	}
}

// The chat menu keeps what's done at a glance; the rest is in the
// settings.
func TestChatMenuIsShort(t *testing.T) {
	m := chatSettingsModel(t)
	var labels []string
	for _, it := range m.chatItemContextMenuItems(0) {
		labels = append(labels, it.label)
	}
	want := "Rename, Pin chat, Mute notifications, Settings, Info, Hide chat, Block contact"
	if got := strings.Join(labels, ", "); got != want {
		t.Errorf("chat menu = %q, want %q", got, want)
	}
}
