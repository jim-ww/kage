package ui

import (
	"strings"
	"testing"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
)

type fakeBlocker struct {
	fakeSuccessSender
	calls []string
}

func (f *fakeBlocker) SetBlocked(accountIdx int, address string, blocked bool) tea.Msg {
	f.calls = append(f.calls, address+" "+map[bool]string{true: "block", false: "unblock"}[blocked])
	return BlockedSetMsg{AccountIdx: accountIdx, Address: address, Blocked: blocked}
}

// TestBlockChatFromMenu: the chat menu blocks a contact once confirmed,
// and the daemon's broadcast marks the chat blocked.
func TestBlockChatFromMenu(t *testing.T) {
	blocker := &fakeBlocker{}
	m := newTestModelWithSender(blocker, nil)
	chat := Chat{Name: "Bob", Address: "bob@example.test"}
	m.accounts = []Account{{Name: "me@example.test", Chats: []list.Item{chat}, Messages: map[int][]Message{}}}
	m.chats.SetItems(m.accounts[0].Chats)
	m.chats.Select(0)
	m.selectedView = viewChats

	m = press(t, m, letter('m'))
	m = press(t, m, letter('b'))
	if len(blocker.calls) != 0 {
		t.Fatal("blocked without confirming")
	}
	m = press(t, m, letter('y'))
	if strings.Join(blocker.calls, "|") != "bob@example.test block" {
		t.Fatalf("daemon calls: %v", blocker.calls)
	}

	m = updated(t, m, ChatSettingMsg{AccountJID: "me@example.test", ChatAddress: "bob@example.test", Setting: ChatBlocked, On: true})
	got := m.accounts[0].Chats[0].(Chat)
	if !got.Blocked || !strings.Contains(got.Title(), blockedChatGlyph) {
		t.Fatalf("after the broadcast: blocked=%v title=%q", got.Blocked, got.Title())
	}

	// Unblocking needs no confirmation.
	m = press(t, m, letter('m'))
	if labels := callMenuLabels(m); !strings.Contains(strings.Join(labels, "|"), "Unblock contact") {
		t.Fatalf("chat menu of a blocked contact: %v", labels)
	}
	m = press(t, m, letter('b'))
	if strings.Join(blocker.calls, "|") != "bob@example.test block|bob@example.test unblock" {
		t.Fatalf("daemon calls: %v", blocker.calls)
	}
}

// TestBlockChatLocally: a block kage keeps itself, on a server that can't
// block, shows apart from the server's, and is undone the same way.
func TestBlockChatLocally(t *testing.T) {
	blocker := &fakeBlocker{}
	m := newTestModelWithSender(blocker, nil)
	chat := Chat{Name: "Bob", Address: "bob@example.test"}
	m.accounts = []Account{{Name: "me@example.test", Chats: []list.Item{chat}, Messages: map[int][]Message{}}}
	m.chats.SetItems(m.accounts[0].Chats)
	m.chats.Select(0)
	m.selectedView = viewChats

	m = updated(t, m, ChatSettingMsg{AccountJID: "me@example.test", ChatAddress: "bob@example.test", Setting: ChatBlockedLocally, On: true})
	got := m.accounts[0].Chats[0].(Chat)
	if got.Blocked || !got.BlockedLocally || !strings.Contains(got.Title(), blockedChatGlyph) {
		t.Fatalf("after the broadcast: blocked=%v locally=%v title=%q", got.Blocked, got.BlockedLocally, got.Title())
	}
	if label := m.chatStatusLabel(got); !strings.Contains(label, "blocked in kage only") {
		t.Errorf("header = %q, want it to say the block is kage's only", label)
	}
	m = press(t, m, letter('m'))
	if labels := callMenuLabels(m); !strings.Contains(strings.Join(labels, "|"), "Unblock contact") {
		t.Fatalf("chat menu of a contact blocked in kage: %v", labels)
	}
	m = press(t, m, letter('b'))
	if strings.Join(blocker.calls, "|") != "bob@example.test unblock" {
		t.Fatalf("daemon calls: %v", blocker.calls)
	}
}

// TestBlockedDomain: a whole server on the blocklist shows on every
// contact there, and the chat menu unblocks the server.
func TestBlockedDomain(t *testing.T) {
	blocker := &fakeBlocker{}
	m := newTestModelWithSender(blocker, nil)
	bob := Chat{Name: "Bob", Address: "bob@spam.test"}
	carol := Chat{Name: "Carol", Address: "carol@example.test"}
	room := Chat{Name: "Room", Address: "room@spam.test", Room: true}
	m.accounts = []Account{{Name: "me@example.test", Chats: []list.Item{bob, carol, room}, Messages: map[int][]Message{}}}
	m.chats.SetItems(m.accounts[0].Chats)
	m.chats.Select(0)
	m.selectedView = viewChats

	m = updated(t, m, ChatSettingMsg{AccountJID: "me@example.test", ChatAddress: "spam.test", Setting: ChatBlockedDomain, On: true})
	chats := m.accounts[0].Chats
	if got := chats[0].(Chat); !got.BlockedDomain || !strings.Contains(got.Title(), blockedChatGlyph) {
		t.Fatalf("bob: blocked=%v title=%q", got.BlockedDomain, got.Title())
	}
	if chats[1].(Chat).BlockedDomain || chats[2].(Chat).BlockedDomain {
		t.Error("a contact elsewhere, or a room, marked blocked")
	}
	if label := m.chatStatusLabel(chats[0].(Chat)); !strings.Contains(label, "spam.test blocked") {
		t.Errorf("header = %q", label)
	}
	m = press(t, m, letter('m'))
	if labels := callMenuLabels(m); !strings.Contains(strings.Join(labels, "|"), "Unblock spam.test") {
		t.Fatalf("chat menu: %v", labels)
	}
	m = press(t, m, letter('b'))
	if strings.Join(blocker.calls, "|") != "spam.test unblock" {
		t.Fatalf("daemon calls: %v", blocker.calls)
	}
	m = updated(t, m, ChatSettingMsg{AccountJID: "me@example.test", ChatAddress: "spam.test", Setting: ChatBlockedDomain, On: false})
	if m.accounts[0].Chats[0].(Chat).BlockedDomain {
		t.Error("still blocked after the server was unblocked")
	}
}
