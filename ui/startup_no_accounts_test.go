package ui

import (
	"errors"
	"strings"
	"testing"
)

// The TUI is built with no accounts at all and runs that way until the
// daemon's snapshot lands - seconds, against a slow server (see runTUI).
// Every key the user can hit in that window reaches a model whose account
// and chat lists are empty, and several handlers index into them.
func TestNoAccountsSurvivesEveryKey(t *testing.T) {
	var plain []rune
	for _, name := range []string{"enter", "esc", "tab", "up", "down", "left", "right",
		"pgup", "pgdown", "home", "end", "space", "backspace", "delete"} {
		plain = append(plain, evKey(name).Code)
	}
	letters := []rune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ/?:0123456789")
	var msgs []keyEvent
	for _, c := range plain {
		msgs = append(msgs, evRawKey(c, "", 0, 0))
		msgs = append(msgs, evRawKey(c, "", modCtrl, 0))
		msgs = append(msgs, evRawKey(c, "", modShift, 0))
		msgs = append(msgs, evRawKey(c, "", modAlt, 0))
	}
	for _, c := range letters {
		msgs = append(msgs, evRawKey(c, string(c), 0, c))
		msgs = append(msgs, evRawKey(c, "", modCtrl, c))
		msgs = append(msgs, evRawKey(c, "", modAlt, c))
	}
	for _, view := range []selectedView{viewAccounts, viewChats, viewChat} {
		for _, msg := range msgs {
			m := newTestModelWithSender(&fakeSuccessSender{}, nil)
			m.width, m.termHeight = 80, 24
			m.updateSizes()
			m.selectedView = view
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Fatalf("view=%v msg=%#v panicked: %v", view, msg, r)
					}
				}()
				next, _ := m.Update(msg)
				_ = next.(Model).View()
			}()
		}
	}
}

// Same window, from the other side: daemon pushes do arrive before the
// snapshot (the daemon is already connected and its events are broadcast to
// every attached client), addressed by account index into lists this model
// doesn't have yet.
func TestNoAccountsSurvivesDaemonEvents(t *testing.T) {
	msgs := []Msg{
		IncomingMessageMsg{AccountIdx: 0, From: "bob@x", Message: Message{ID: "m1", Content: "hi"}},
		ChatAddedMsg{AccountIdx: 0, Chat: Chat{Name: "bob", Address: "bob@x"}},
		ChatRemovedMsg{AccountIdx: 0, Address: "bob@x"},
		PresenceMsg{AccountIdx: 0, From: "bob@x", Presence: PresenceOnline},
		TypingMsg{AccountIdx: 0, From: "bob@x", Typing: true},
		MessageCorrectedMsg{AccountIdx: 0, From: "bob@x", ReplaceID: "m1", NewContent: "edited"},
		MessageRetractedMsg{AccountIdx: 0, From: "bob@x", RetractID: "m1"},
		MessageDeliveredMsg{AccountIdx: 0, From: "bob@x", MessageID: "m1"},
		MessageReactionsMsg{AccountIdx: 0, From: "bob@x", MessageID: "m1"},
		HistorySyncedMsg{AccountIdx: 0, From: "bob@x", Messages: []Message{{ID: "h1"}}},
		HistoryWindowMsg{AccountIdx: 0, From: "bob@x", Messages: []Message{{ID: "h1"}}},
		HistorySyncStartedMsg{AccountIdx: 0},
		HistorySyncFinishedMsg{AccountIdx: 0},
		AccountLiveMsg{Index: 0, NewChats: nil},
		AccountConnectErrorMsg{Index: 0, Err: errTestConnect},
		openPendingChatMsg{},
	}
	for _, msg := range msgs {
		m := newTestModelWithSender(&fakeSuccessSender{}, nil)
		m.width, m.termHeight = 80, 24
		m.updateSizes()
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("msg=%T panicked: %v", msg, r)
				}
			}()
			next, cmd := m.Update(msg)
			_ = next.(Model).View()
			drainCmds(cmd)
		}()
	}
}

var errTestConnect = errors.New("connect failed")

// A snapshot that never arrives must say so: with the model starting empty,
// a dropped snapshot otherwise looks exactly like a user with no configured
// accounts.
func TestFailedAccountsSnapshotIsReported(t *testing.T) {
	m := newTestModelWithSender(&fakeSuccessSender{}, nil)
	m.width, m.termHeight = 80, 24
	m.updateSizes()

	next, _ := m.Update(AccountsSnapshotMsg{Err: "daemon said no"})
	m = next.(Model)
	if !strings.Contains(m.noticeText, "daemon said no") {
		t.Fatalf("notice after a failed snapshot = %q, want it to name the error", m.noticeText)
	}
}

// Until the snapshot lands the TUI says it's loading, and no longer after.
func TestLoadingIsShownUntilTheSnapshot(t *testing.T) {
	for _, snapshot := range []AccountsSnapshotMsg{
		snapshotWithChat(Chat{Name: "bob", Address: "bob@example.test"}),
		{Err: "daemon said no"},
	} {
		m := newSnapshotTestModel(&fakeSuccessSender{}, "")
		m = updated(t, m, WindowSizeMsg{Width: 80, Height: 24})
		if !strings.Contains(screenText(m), "loading chats") {
			t.Fatalf("nothing says the chats are loading:\n%s", screenText(m))
		}
		m = updated(t, m, snapshot)
		if strings.Contains(screenText(m), "loading chats") {
			t.Fatalf("still loading after the snapshot (error %q):\n%s", snapshot.Err, screenText(m))
		}
	}
}
