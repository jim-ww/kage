package ui

import (
	"testing"
	"time"
)

// TestLoadedChatsKeepTheirHistory: the chats coming online loads each get
// their own history, whatever this TUI's list has come to hold meanwhile.
func TestLoadedChatsKeepTheirHistory(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	said := func(text string) []Message { return []Message{{ID: text, Content: text, SentAt: at}} }
	loaded := []Chat{
		{Name: "Dave", Address: "dave@x", LastMessage: "from dave", LastActivity: at},
		{Name: "Erin", Address: "erin@x", LastMessage: "from erin", LastActivity: at.Add(time.Hour), Hidden: true},
		{Name: "Fred", Address: "fred@x"},
		{Name: "Gina", Address: "gina@x", LastMessage: "from gina", LastActivity: at.Add(time.Minute)},
	}
	messages := map[int][]Message{0: said("from dave"), 1: said("from erin"), 3: said("from gina")}
	more := map[int]bool{0: true, 1: false, 2: false, 3: false}

	arrivals := map[string]Msg{
		"connected":   AccountLiveMsg{NewChats: loaded, NewMessages: messages, NewHistoryMore: more},
		"back online": AccountStatusChangedMsg{NewChats: loaded, NewMessages: messages, NewHistoryMore: more},
	}
	hide := ChatSettingMsg{AccountJID: "me@x", ChatAddress: "bob@x", Setting: ChatHidden, On: true}
	lists := map[string][]Msg{
		"as the daemon's":       nil,
		"one hidden":            {hide},
		"one from a stranger":   {ChatAddedMsg{Chat: Chat{Name: "Zed", Address: "zed@x"}, Messages: said("from zed")}},
		"one loaded is listed":  {ChatAddedMsg{Chat: Chat{Name: "gina@x", Address: "gina@x"}}},
		"one listed has newer":  {ChatAddedMsg{Chat: Chat{Name: "Dave", Address: "dave@x"}, Messages: said("newer")}},
		"one loaded was hidden": {ChatAddedMsg{Chat: Chat{Name: "Erin", Address: "erin@x"}, Messages: said("from erin")}, ChatSettingMsg{AccountJID: "me@x", ChatAddress: "erin@x", Setting: ChatHidden, On: true}},
	}
	for arrival, live := range arrivals {
		for list, before := range lists {
			t.Run(arrival+", "+list, func(t *testing.T) {
				m := syncTestModel(&fakeSuccessSender{})
				m.accounts[0].Messages = map[int][]Message{0: said("from bob"), 1: said("from carol")}
				m.chats.SelectItem(1)
				for _, msg := range append(before, live) {
					next, _ := m.Update(msg)
					m = next.(Model)
				}

				want := map[string]string{
					"bob@x": "from bob", "carol@x": "from carol", "zed@x": "from zed",
					"dave@x": "from dave", "fred@x": "", "gina@x": "from gina",
				}
				if list == "one listed has newer" {
					want["dave@x"] = "newer"
				}
				listed := map[string]bool{}
				for i, chat := range m.accounts[0].Chats {
					if listed[chat.Address] {
						t.Errorf("%s is listed twice", chat.Address)
					}
					listed[chat.Address] = true
					got := ""
					if msgs := m.accounts[0].Messages[i]; len(msgs) > 0 {
						got = msgs[0].Content
					}
					if got != want[chat.Address] {
						t.Errorf("%s's history is %q, want %q", chat.Address, got, want[chat.Address])
					}
					if older := m.accounts[0].HistoryMore[i]; older != (got == "from dave") {
						t.Errorf("%s has older history: %v", chat.Address, older)
					}
				}
				for _, addr := range []string{"carol@x", "dave@x", "fred@x", "gina@x"} {
					if !listed[addr] {
						t.Errorf("%s isn't listed", addr)
					}
				}
				if gina, _ := chatNamed(m, "gina@x"); gina.Name != "Gina" || gina.LastMessage != "from gina" {
					t.Errorf("gina's row is %q, last message %q", gina.Name, gina.LastMessage)
				}
				if erin := m.hiddenChats[0]["erin@x"]; listed["erin@x"] || len(erin.messages) != 1 || erin.messages[0].Content != "from erin" {
					t.Errorf("erin, hidden: listed %v, history %v", listed["erin@x"], erin.messages)
				}
				if got := m.selectedAddress(); got != "carol@x" {
					t.Errorf("%q is selected, want carol@x", got)
				}
			})
		}
	}
}
