package ui

import "testing"

type lastChatRecorder struct {
	fakeSuccessSender
	last LastChat
}

func (r *lastChatRecorder) SaveState(c StateChange) error {
	if l, ok := c.(LastChat); ok {
		r.last = l
	}
	return nil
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
