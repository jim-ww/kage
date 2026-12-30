package ui

import (
	"errors"
	"testing"
)

const alongside = "carol@example.test"

// hiddenModel is bob's chat hidden with own in it, carol's open, and the
// daemon answering with the latest of bob's history as it's now.
func hiddenModel(t *testing.T, now HistoryWindowMsg, own ...Message) (Model, *replayLoader) {
	t.Helper()
	loader := &replayLoader{fakeSuccessSender: &fakeSuccessSender{}, reply: now}
	m := unsentModel(t, own...)
	m.daemon = loader
	m.accounts[0].Chats = append(m.accounts[0].Chats, Chat{Address: alongside})
	m.chats.SetItems(chatItems(m.accounts[0].Chats))
	m.hideChat(0, m.chatIndexByAddress(0, previewed))
	if m.selectedAddress() != alongside {
		t.Fatalf("now in %q", m.selectedAddress())
	}
	return m, loader
}

// answered applies the daemon's answer to the history load cmd starts.
func answered(t *testing.T, m Model, cmd Cmd) Model {
	t.Helper()
	window, ok := findMsg[HistoryWindowMsg](cmd)
	if !ok {
		t.Fatal("the history isn't loaded")
	}
	return page(t, m, window)
}

func historyNow(ids ...Message) HistoryWindowMsg {
	return HistoryWindowMsg{From: previewed, HasOlder: true, Messages: ids}
}

// unhides are the ways a hidden chat comes back without a message.
var unhides = map[string]func(*Model) Cmd{
	"by the contact manager": func(m *Model) Cmd { return m.unhideChat(0, previewed) },
	"by opening it":          func(m *Model) Cmd { return m.openChatByAddress(0, previewed) },
	"by another client": func(m *Model) Cmd {
		return m.applyChatSetting(ChatSettingMsg{ChatAddress: previewed, Setting: ChatHidden})
	},
}

// TestUnhiddenChatShowsHistoryAsItIs: what was deleted, edited and written
// while a chat was hidden shows once it's back, and is previewed.
func TestUnhiddenChatShowsHistoryAsItIs(t *testing.T) {
	edited := stored("d", 4)
	edited.Content = "D"
	for changed, tc := range map[string]struct {
		msg           Msg
		now           HistoryWindowMsg
		want, preview string
	}{
		"deleted": {MessagePurgedMsg{Peer: previewed, MessageID: "e"}, historyNow(stored("d", 4)), "d", "d"},
		"edited":  {MessageCorrectedMsg{From: previewed, ReplaceID: "d", NewContent: "D"}, historyNow(edited), "D", "D"},
		"written": {IncomingMessageMsg{From: previewed, Message: stored("f", 6)}, historyNow(stored("e", 5), stored("f", 6)), "ef", "f"},
		"synced":  {HistorySyncedMsg{From: previewed, Messages: []Message{stored("f", 6)}}, historyNow(stored("e", 5), stored("f", 6)), "ef", "f"},
	} {
		for way, unhide := range unhides {
			t.Run(changed+", "+way, func(t *testing.T) {
				m, loader := hiddenModel(t, tc.now)
				m.autoUnhideDisabled = true
				m = run(t, m, tc.msg)
				m = answered(t, m, unhide(&m))
				wantLoaded(t, m, tc.want)
				if got := previewedChat(t, m).LastMessage; got != tc.preview {
					t.Errorf("previewed %q, want %q", got, tc.preview)
				}
				if loader.calls != 1 {
					t.Errorf("loaded %d times", loader.calls)
				}
				if m.currentAccount == 0 && len(m.loadingHistoryWindow) != 0 {
					t.Errorf("still loading %v", m.loadingHistoryWindow)
				}
				if way == "by opening it" && m.selectedMsg != len(m.currentMessages())-1 {
					t.Errorf("message %d is selected, want the last", m.selectedMsg)
				}
			})
		}
	}
}

// TestHiddenMidHistory: a chat hidden while its older messages were read is
// back at the latest.
func TestHiddenMidHistory(t *testing.T) {
	m := page(t, unsentModel(t), oldest)
	m.daemon = &replayLoader{fakeSuccessSender: &fakeSuccessSender{}, reply: latest}
	m.hideChat(0, 0)
	m = answered(t, m, m.unhideChat(0, previewed))
	m = run(t, m, IncomingMessageMsg{From: previewed, Message: stored("f", 6)})
	wantLoaded(t, m, "def")
}

// TestMessagesUnhidingChat: those written to a hidden chat, back with the
// first, are shown once each, whichever of them the history load saw.
func TestMessagesUnhidingChat(t *testing.T) {
	d, e, f, g := stored("d", 4), stored("e", 5), stored("f", 6), stored("g", 7)
	for name, now := range map[string]HistoryWindowMsg{
		"first": historyNow(d, e, f),
		"both":  historyNow(d, e, f, g),
	} {
		t.Run(name, func(t *testing.T) {
			m, _ := hiddenModel(t, now)
			next, cmd := m.Update(IncomingMessageMsg{From: previewed, Message: f})
			m = run(t, next.(Model), IncomingMessageMsg{From: previewed, Message: g})
			wantLoaded(t, m, "fg")
			m = answered(t, m, cmd)
			wantLoaded(t, m, "defg")
			if got := previewedChat(t, m).LastMessage; got != "g" {
				t.Errorf("previewed %q", got)
			}
		})
	}
}

// TestUnhiddenWithoutIDIsOne: a message without a stanza ID is told by its
// row from the copy the history has.
func TestUnhiddenWithoutIDIsOne(t *testing.T) {
	f := stored("f", 6)
	f.ID = ""
	m, _ := hiddenModel(t, historyNow(stored("e", 5), f))
	live := f
	live.SentAt = live.SentAt.Add(1)
	next, cmd := m.Update(IncomingMessageMsg{From: previewed, Message: live})
	m = answered(t, next.(Model), cmd)
	wantLoaded(t, m, "ef")
}

// TestUnhiddenLoadFails: a history that couldn't be loaded is once the chat
// is opened.
func TestUnhiddenLoadFails(t *testing.T) {
	m, loader := hiddenModel(t, HistoryWindowMsg{From: previewed, Err: errors.New("no daemon")})
	m = answered(t, m, m.unhideChat(0, previewed))
	wantLoaded(t, m, "")
	if got := previewedChat(t, m).LastMessage; got != "e" {
		t.Errorf("previewed %q, want the last known", got)
	}
	loader.reply = latest
	m = answered(t, m, m.openChatByAddress(0, previewed))
	wantLoaded(t, m, "de")
}

// TestUnhiddenByMessageLoadFails: with the message that brought the chat back
// alone loaded, the history before it is still there to page to.
func TestUnhiddenByMessageLoadFails(t *testing.T) {
	m, loader := hiddenModel(t, HistoryWindowMsg{From: previewed, Err: errors.New("no daemon")})
	next, cmd := m.Update(IncomingMessageMsg{From: previewed, Message: stored("f", 6)})
	m = answered(t, next.(Model), cmd)
	wantLoaded(t, m, "f")
	m.openChatByAddress(0, previewed)
	loader.reply = historyNow(stored("d", 4), stored("e", 5), stored("f", 6))
	m = answered(t, m, m.maybeLoadOlderHistory())
	wantLoaded(t, m, "def")
}

// TestUnsentInHiddenChat: our unsent messages are there once the chat is
// back, as they became while it was hidden.
func TestUnsentInHiddenChat(t *testing.T) {
	for name, tc := range map[string]struct {
		own  []Message
		msg  Msg
		want string
	}{
		"untouched":         {[]Message{unsentMsg("X", 6)}, nil, "deX"},
		"deleted":           {[]Message{unsentMsg("X", 6)}, OutboxDeletedMsg{To: previewed, LocalID: "lX"}, "de"},
		"sent":              {[]Message{unsentMsg("X", 6)}, MessageSendResolvedMsg{To: previewed, LocalID: "lX", ID: "x"}, "de"},
		"upload failed":     {nil, fileFailed, "de[failed: f.png]"},
		"upload queued":     {nil, fileQueued, "de[queued: f.png]"},
		"upload sent":       {nil, fileSent, "de"},
		"retry of it fails": {[]Message{{LocalID: "lf", IsMe: true, Failed: true, Content: "X"}}, fileFailed, "de[failed: f.png]"},
	} {
		t.Run(name, func(t *testing.T) {
			m, _ := hiddenModel(t, latest, tc.own...)
			if tc.msg != nil {
				m = run(t, m, tc.msg)
			}
			if !m.isChatHidden(0, previewed) {
				t.Fatal("the chat is back by itself")
			}
			m = answered(t, m, m.unhideChat(0, previewed))
			wantLoaded(t, m, tc.want)
		})
	}
}
