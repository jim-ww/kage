package ui

import "testing"

type lastChatRecorder struct {
	fakeSuccessSender
	last    LastChat
	account LastAccount
}

func (r *lastChatRecorder) SaveState(c StateChange) error {
	switch c := c.(type) {
	case LastChat:
		r.last = c
	case LastAccount:
		r.account = c
	}
	return nil
}

// An account switched to is the one last in use, without a chat being opened
// in it; so is the one kage started in as the default, once it no longer is.
func TestAccountInUseIsSaved(t *testing.T) {
	rec := &lastChatRecorder{}
	m := newTestModelWithSender(rec, nil)
	m, cmd := m.onAccountsSnapshot(AccountsSnapshotMsg{
		Accounts:       []Account{{Name: "backup@example.test"}, {Name: "main@example.test"}},
		StartAccount:   1,
		DefaultAccount: 1,
	})
	drainCmds(cmd)
	drainCmds(m.actionToggleDefaultAccount(1))
	if rec.account != "main@example.test" {
		t.Errorf("default unset: saved %q, want main's", rec.account)
	}
	drainCmds(m.pickAccount(0))
	if rec.account != "backup@example.test" {
		t.Errorf("switched: saved %q, want backup's", rec.account)
	}
}

// Moving focus into the chat pane, not only opening the chat with enter,
// makes it the one reopened at startup.
func TestEnteringTheChatPaneSavesTheLastChat(t *testing.T) {
	rec := &lastChatRecorder{}
	m := newTestModelWithSender(rec, nil)
	m.accounts = []Account{
		{Name: "backup@example.test", Chats: []Chat{{Address: "carol@example.test"}}},
		{Name: "main@example.test", Chats: []Chat{{Address: "bob@example.test"}}},
	}
	m.currentAccount = 0
	m.chats.SetItems(chatItems(m.accounts[0].Chats))
	m.pickAccount(1)
	drainCmds(m.enterChatPane())
	if want := (LastChat{AccountJID: "main@example.test", ChatAddress: "bob@example.test"}); rec.last != want {
		t.Fatalf("last chat saved = %+v, want %+v", rec.last, want)
	}
}
