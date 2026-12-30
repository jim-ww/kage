package ui

import (
	"reflect"
	"testing"
)

// listedRow is chat listed after the one open.
func listedRow(t *testing.T, chat Chat) Model {
	t.Helper()
	return hiddenChatsModel(t, &fakeChatHider{}, Chat{Address: "z@x"}, chat)
}

// hiddenRow is listedRow with chat hidden.
func hiddenRow(t *testing.T, chat Chat) Model {
	t.Helper()
	m := listedRow(t, chat)
	m.hideChat(0, 1)
	return m
}

// TestHiddenRowFollows: whatever changes a listed chat's row changes a
// hidden one's just as well.
func TestHiddenRowFollows(t *testing.T) {
	const jid = "me@localhost"
	bob := Chat{Name: "Bob", Address: "bob@x", Resources: []ResourcePresence{{Resource: "phone", Presence: PresenceOnline}}, Presence: PresenceOnline}
	ann := Chat{Name: "Ann", Address: "room@x/Ann", PrivateRoom: "room@x", Presence: PresenceOnline}
	pushed := bob
	pushed.Name, pushed.Subscription = "Robert", "both"

	for name, tc := range map[string]struct {
		chat Chat
		msg  Msg
		got  func(Chat) any
		want any
	}{
		"unread":        {bob, ChatUnreadMsg{AccountJID: jid, ChatAddress: "bob@x", Count: 3}, func(c Chat) any { return c.Unread }, 3},
		"draft":         {bob, ChatDraftMsg{AccountJID: jid, ChatAddress: "bob@x", Text: "hi"}, func(c Chat) any { return c.Draft }, "hi"},
		"offline":       {bob, PresenceMsg{From: "bob@x", Resource: "phone", Presence: PresenceOffline}, func(c Chat) any { return c.Presence }, PresenceOffline},
		"device":        {bob, DeviceNameMsg{From: "bob@x", Resource: "phone", Name: "Pixel"}, func(c Chat) any { return c.Resources[0].Name }, "Pixel"},
		"renamed here":  {bob, chatRenamedMsg{address: "bob@x", old: "Bob", name: "Robert"}, func(c Chat) any { return c.Name }, "Robert"},
		"contact":       {bob, ChatAddedMsg{Chat: pushed}, func(c Chat) any { return c.Name + " " + c.Subscription }, "Robert both"},
		"coming online": {bob, AccountLiveMsg{NewChats: []Chat{pushed}}, func(c Chat) any { return c.Name + " " + c.Subscription }, "Robert both"},
		"muted":         {bob, ChatSettingMsg{AccountJID: jid, ChatAddress: "bob@x", Setting: ChatMuted, On: true}, func(c Chat) any { return c.Muted }, true},
		"left the room": {ann, RoomStateMsg{Room: "room@x"}, func(c Chat) any { return c.Presence }, PresenceOffline},
	} {
		if reflect.DeepEqual(tc.got(tc.chat), tc.want) {
			t.Fatalf("%s: nothing to change", name)
		}
		for where, m := range map[string]Model{
			"listed": listedRow(t, tc.chat),
			"hidden": hiddenRow(t, tc.chat),
		} {
			t.Run(name+", "+where, func(t *testing.T) {
				hidden := where == "hidden"
				m = run(t, m, tc.msg)
				if m.isChatHidden(0, tc.chat.Address) != hidden {
					t.Fatal("the chat moved")
				}
				m.unhideChat(0, tc.chat.Address)
				chat, ok := chatNamed(m, tc.chat.Address)
				if !ok {
					t.Fatal("it isn't listed")
				}
				if got := tc.got(chat); !reflect.DeepEqual(got, tc.want) {
					t.Errorf("got %v, want %v", got, tc.want)
				}
			})
		}
	}
}

// TestHiddenWhileTyping: a chat hidden while they type isn't back with them
// typing still.
func TestHiddenWhileTyping(t *testing.T) {
	m := hiddenChatsModel(t, &fakeChatHider{}, Chat{Address: "bob@x"}, Chat{Address: "z@x"})
	m.setPeerTyping(0, "bob@x", "", true)
	m.setPeerTyping(0, "bob@x", "ann", true)
	m.hideChat(0, 0)
	m.setPeerTyping(0, "bob@x", "", false)
	m.unhideChat(0, "bob@x")
	if chat, _ := chatNamed(m, "bob@x"); chat.Typing || len(chat.TypingNicks) != 0 {
		t.Errorf("typing %v, %v", chat.Typing, chat.TypingNicks)
	}
}

// TestHiddenContactRemoved: a hidden contact removed, here or by another
// client, is gone from the contact manager.
func TestHiddenContactRemoved(t *testing.T) {
	for name, msg := range map[string]Msg{
		"here":      ContactRemovedMsg{Address: "Bob@x"},
		"elsewhere": ChatRemovedMsg{Address: "Bob@x"},
	} {
		t.Run(name, func(t *testing.T) {
			m := hiddenRow(t, Chat{Address: "Bob@x"})
			m.openContactManager()
			m = run(t, m, msg)
			if got := m.contactsOf(0); len(got) != 1 || got[0].Address != "z@x" {
				t.Errorf("the contacts are %v", got)
			}
		})
	}
}

// TestHiddenContactAddedAgain: adding a hidden contact brings its chat back,
// the one there is.
func TestHiddenContactAddedAgain(t *testing.T) {
	m := hiddenRow(t, Chat{Address: "bob@x", Draft: "hi"})
	m.openContactManager()
	m.openAddContact("bob@x")
	m = run(t, m, ContactAddedMsg{Address: "bob@x"})
	if got := m.contactsOf(0); len(got) != 2 {
		t.Errorf("%d contacts, want bob once", len(got))
	}
	if chat, ok := chatNamed(m, "bob@x"); !ok || chat.Draft != "hi" {
		t.Errorf("listed %v, draft %q", ok, chat.Draft)
	}
}
