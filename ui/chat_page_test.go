package ui

import (
	"strings"
	"testing"
)

// chatSettingsRow is what label on the selected chat's page runs.
func chatSettingsRow(t *testing.T, m *Model, label string) func(*Model) Cmd {
	t.Helper()
	chat, ok := m.currentChat()
	if !ok {
		t.Fatal("no chat selected")
	}
	for _, s := range m.chatSettings(chat, nil) {
		for _, r := range s.rows {
			if r.label == label && r.run != nil {
				return r.run
			}
		}
	}
	t.Fatalf("the chat page has no %q", label)
	return nil
}

func chatPageModel(t *testing.T) Model {
	t.Helper()
	m := newTestModelWithManyMessages(3)
	m.accounts[0].Chats = []Chat{{Name: "Bob", Address: "bob@example.test"}, {Name: "Carol", Address: "carol@example.test"}}
	m.chats.SetItems(chatItems(m.accounts[0].Chats))
	m.chats.Select(0)
	m.width, m.termHeight = 100, 40
	m.updateSizes()
	return m
}

// chatPageOf is the open chat page, or nil.
func chatPageOf(m Model) *chatPageBody {
	if md := m.modals.Find(chatInfoModalID); md != nil {
		b, _ := md.Body.(*chatPageBody)
		return b
	}
	return nil
}

// The chat's name at the top of the chat and the chat menu's Info and
// settings both open the page; the top row has no gear.
func TestChatPageOpens(t *testing.T) {
	m := chatPageModel(t)
	next, _ := clickZone(t, m, zoneChatStatusBar)
	if chatPageOf(next) == nil || modalTitle(next) != "Bob" {
		t.Errorf("clicking the name opened %q, want Bob's page", modalTitle(next))
	}
	m.selectedView = viewChats
	next = press(t, m, evText("m"))
	next = press(t, next, evText("i"))
	if chatPageOf(next) == nil {
		t.Errorf("the chat menu's i opened %q, want Bob's page", modalTitle(next))
	}
	m.icons = true
	if first := strings.Split(plainText(m.View()), "\n")[0]; strings.Contains(first, "⚙") {
		t.Errorf("top row %q: want no gear, the settings' is at the sidebar's foot", first)
	}
}

// The page shows what's set now, follows a change made from it, and
// says what's set in words, not mode names.
func TestChatPageShowsWhatsSet(t *testing.T) {
	m := chatPageModel(t)
	m.actionChatInfo()
	view := plainText(m.modals.View())
	for _, want := range []string{"bob@example.test", "Notifications", "on", "Pinned to the top", "OMEMO (default)", "Block contact", "copy address"} {
		if !strings.Contains(view, want) {
			t.Errorf("page lacks %q:\n%s", want, view)
		}
	}
	m.accounts[0].Chats[0].Muted = true
	m.chats.SetItems(chatItems(m.accounts[0].Chats))
	m = updated(t, m, noticeClearMsg{})
	if view := plainText(m.modals.View()); !strings.Contains(view, "muted") {
		t.Errorf("page doesn't follow the mute:\n%s", view)
	}
}

// Their vCard lands on the page as rows, an address copying itself.
func TestChatPageVCard(t *testing.T) {
	m := chatPageModel(t)
	m.actionChatInfo()
	if !strings.Contains(plainText(m.modals.View()), "loading…") {
		t.Error("no sign the profile is on its way")
	}
	m = updated(t, m, VCardMsg{AccountIdx: 0, JID: "bob@example.test", Card: VCard{FullName: "Bob Builder", Emails: []string{"bob@mail.test"}}})
	view := plainText(m.modals.View())
	if !strings.Contains(view, "Bob Builder") || !strings.Contains(view, "bob@mail.test") {
		t.Fatalf("vCard not shown:\n%s", view)
	}
	var email *settingsRow
	for _, s := range chatPageOf(m).page.sections {
		for i := range s.rows {
			if s.rows[i].label == "Email" {
				email = &s.rows[i]
			}
		}
	}
	if email == nil || email.run == nil || email.opens() {
		t.Errorf("the email row %+v should copy at once", email)
	}
}

// Its rows act on the selected chat: once that's another, the page closes
// rather than act on the wrong one.
func TestChatPageClosesWhenTheChatChanges(t *testing.T) {
	m := chatPageModel(t)
	m.actionChatInfo()
	m.chats.Select(1)
	m = updated(t, m, noticeClearMsg{})
	if m.modals.Find(chatInfoModalID) != nil {
		t.Error("the page stayed open for another chat")
	}
}

// The chat menu keeps what's done at a glance; the rest is on the page.
func TestChatMenuIsShort(t *testing.T) {
	m := chatPageModel(t)
	var labels []string
	for _, it := range m.chatItemContextMenuItems(0) {
		labels = append(labels, it.label)
	}
	want := "Rename, Pin chat, Mute notifications, Send a file directly, Info and settings, Hide chat, Block contact"
	if got := strings.Join(labels, ", "); got != want {
		t.Errorf("chat menu = %q, want %q", got, want)
	}
}
