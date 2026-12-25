package ui

import (
	"testing"
)

type fakeResyncer struct {
	stubDaemon
	calls []string
}

func (f *fakeResyncer) ResyncChat(accountIdx int, address string) Msg {
	f.calls = append(f.calls, address)
	return ChatResyncedMsg{AccountIdx: accountIdx, Address: address, Recovered: 4}
}

func TestResyncChatSetting(t *testing.T) {
	d := &fakeResyncer{}
	m := newTestModelWithSender(d, nil)
	chat := Chat{Name: "Bob", Address: "bob@example.test"}
	m.accounts = []Account{{Name: "me@example.test", Chats: []Chat{chat}, Messages: map[int][]Message{}}}
	m.chats.SetItems(chatItems(m.accounts[0].Chats))
	m.chats.Select(0)

	run := chatSettingsRow(t, &m, "Re-sync history from the server")
	batch, ok := run(&m)().(BatchMsg)
	if !ok || len(batch) != 2 {
		t.Fatalf("action returned %T, want the notice and the daemon call", batch)
	}
	result := batch[1]()
	if len(d.calls) != 1 || d.calls[0] != "bob@example.test" {
		t.Fatalf("ResyncChat calls: %v", d.calls)
	}

	next, _ := m.Update(result)
	if got := next.(Model).noticeText; got != "re-sync: 4 messages recovered" {
		t.Errorf("notice = %q", got)
	}
}
