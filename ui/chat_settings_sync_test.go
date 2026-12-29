package ui

import (
	"errors"
	"testing"
)

// recordingSettingsSender fails the test if a setting arriving from another
// TUI gets persisted again by this one.
type recordingSettingsSender struct {
	fakeSuccessSender
	persisted []string
}

func (r *recordingSettingsSender) SetChatFlag(_, addr string, flag ChatSetting, _ bool) error {
	r.persisted = append(r.persisted, string(flag)+" "+addr)
	return nil
}

func syncTestModel(sender Daemon) Model {
	m := newTestModelWithSender(sender, nil)
	chats := []Chat{Chat{Name: "Bob", Address: "bob@x"}, Chat{Name: "Carol", Address: "carol@x"}}
	m.accounts = []Account{{Name: "me@x", Chats: chats, Messages: map[int][]Message{}}}
	m.chats.SetItems(chatItems(chats))
	return m
}

func chatNamed(m Model, addr string) (Chat, bool) {
	idx := m.chatIndexByAddress(0, addr)
	if idx < 0 {
		return Chat{}, false
	}
	return m.accounts[0].Chats[idx], true
}

func TestChatSettingFromAnotherTUI(t *testing.T) {
	sender := &recordingSettingsSender{}
	m := syncTestModel(sender)
	apply := func(msg ChatSettingMsg) {
		next, cmd := m.Update(msg)
		nonIdleCmd(cmd)
		m = next.(Model)
	}

	apply(ChatSettingMsg{AccountJID: "me@x", ChatAddress: "carol@x", Setting: ChatPinned, On: true})
	apply(ChatSettingMsg{AccountJID: "me@x", ChatAddress: "carol@x", Setting: ChatMuted, On: true})
	apply(ChatSettingMsg{AccountJID: "me@x", ChatAddress: "carol@x", Setting: ChatEncryption, Mode: "none"})
	carol, _ := chatNamed(m, "carol@x")
	if !carol.Pinned || !carol.Muted || carol.EncryptionMode != "none" {
		t.Fatalf("carol after settings: %+v", carol)
	}
	if first := m.accounts[0].Chats[0]; first.Address != "carol@x" {
		t.Fatalf("pinning didn't re-sort: first is %s", first.Address)
	}

	apply(ChatSettingMsg{AccountJID: "me@x", ChatAddress: "bob@x", Setting: ChatHidden, On: true})
	if _, ok := chatNamed(m, "bob@x"); ok || !m.isChatHidden(0, "bob@x") {
		t.Fatal("hiding from another TUI didn't hide bob")
	}
	// A setting changed while hidden shows once it's unhidden.
	apply(ChatSettingMsg{AccountJID: "me@x", ChatAddress: "bob@x", Setting: ChatMuted, On: true})
	apply(ChatSettingMsg{AccountJID: "me@x", ChatAddress: "bob@x", Setting: ChatHidden, On: false})
	if bob, ok := chatNamed(m, "bob@x"); !ok || !bob.Muted {
		t.Fatalf("bob after unhiding: %+v (found %v)", bob, ok)
	}

	if len(sender.persisted) != 0 {
		t.Fatalf("settings from another TUI were persisted again: %v", sender.persisted)
	}
	// Another account's setting leaves this one alone.
	apply(ChatSettingMsg{AccountJID: "other@x", ChatAddress: "bob@x", Setting: ChatPinned, On: true})
	if bob, _ := chatNamed(m, "bob@x"); bob.Pinned {
		t.Fatal("another account's pin applied here")
	}
}

// TestAccountStatusAppliedOnce checks chats loaded by coming back online
// arrive once: through the broadcast, not again through the requesting
// TUI's own RPC result.
func TestAccountStatusAppliedOnce(t *testing.T) {
	m := syncTestModel(&fakeSuccessSender{})
	newChats := []Chat{Chat{Name: "Dave", Address: "dave@x"}}
	for _, msg := range []Msg{
		AccountStatusChangedMsg{Index: 0, Status: PresenceAway, NewChats: newChats},
		AccountStatusSetMsg{Index: 0, Status: PresenceAway},
	} {
		next, _ := m.Update(msg)
		m = next.(Model)
	}
	if m.accounts[0].Status != PresenceAway {
		t.Fatalf("status %v", m.accounts[0].Status)
	}
	if n := len(m.accounts[0].Chats); n != 3 {
		t.Fatalf("%d chats, want 3 (dave added exactly once)", n)
	}
}

// TestConnectErrorGoesWithItsCause: why an account isn't connected is shown
// until it's online, or the user takes it offline.
func TestConnectErrorGoesWithItsCause(t *testing.T) {
	failed := AccountConnectErrorMsg{Index: 0, Err: errors.New("no route")}
	for name, tc := range map[string]struct {
		msgs []Msg
		want string
	}{
		"failed":                 {[]Msg{failed}, "no route"},
		"offline by itself":      {[]Msg{AccountStatusChangedMsg{Status: PresenceOffline}, failed}, "no route"},
		"status chosen meantime": {[]Msg{failed, AccountStatusChangedMsg{Status: PresenceAway}}, "no route"},
		"taken offline":          {[]Msg{failed, AccountStatusChangedMsg{Status: PresenceOffline}}, ""},
		"back online":            {[]Msg{failed, AccountStatusChangedMsg{Status: PresenceAway}, AccountLiveMsg{}}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			m := syncTestModel(&fakeSuccessSender{})
			m.accounts[0].Connecting = true
			for _, msg := range tc.msgs {
				next, _ := m.Update(msg)
				m = next.(Model)
			}
			if got := m.accounts[0]; got.ConnectError != tc.want || got.Connecting {
				t.Errorf("error %q, connecting %v, want %q", got.ConnectError, got.Connecting, tc.want)
			}
		})
	}
}
