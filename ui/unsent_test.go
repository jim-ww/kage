package ui

import (
	"errors"
	"testing"
	"time"
)

func stored(id string, at int64) Message {
	return Message{ID: id, StoreID: at, Content: id, SentAt: time.Unix(at, 0)}
}

// The windows of a history of a to e: its start, its middle and its end.
var (
	oldest = HistoryWindowMsg{From: previewed, HasNewer: true, Messages: []Message{stored("a", 1), stored("b", 2)}}
	middle = HistoryWindowMsg{From: previewed, HasOlder: true, HasNewer: true, Messages: []Message{stored("b", 2), stored("d", 4)}}
	latest = HistoryWindowMsg{From: previewed, HasOlder: true, Messages: []Message{stored("d", 4), stored("e", 5)}}
)

func unsentMsg(content string, at int64) Message {
	return Message{LocalID: "l" + content, Content: content, IsMe: true, Pending: true, SentAt: time.Unix(at, 0)}
}

// unsentModel is bob's chat open on the latest messages and own.
func unsentModel(t *testing.T, own ...Message) Model {
	t.Helper()
	m := newTestModelWithMessages(nil, &fakeSuccessSender{})
	m = run(t, m, WindowSizeMsg{Width: 100, Height: 30})
	m = run(t, m, latest)
	m.appendAndTrim(0, 0, own...)
	m.syncPreview(0, 0)
	return m
}

func page(t *testing.T, m Model, windows ...HistoryWindowMsg) Model {
	t.Helper()
	for _, window := range windows {
		window.Messages = append([]Message(nil), window.Messages...)
		m = run(t, m, window)
	}
	return m
}

func wantLoaded(t *testing.T, m Model, want string) {
	t.Helper()
	if got := contents(m.accounts[0].Messages[m.chatIndexByAddress(0, previewed)]); got != want {
		t.Errorf("loaded %q, want %q", got, want)
	}
}

// TestUnsentOutlivesPaging: our message queued, failed or on its way is
// there again, once, after a look at older messages, and never among them.
func TestUnsentOutlivesPaging(t *testing.T) {
	for name, state := range map[string]func(*Message){
		"queued":     func(*Message) {},
		"failed":     func(msg *Message) { msg.Pending, msg.Failed = false, true },
		"on its way": func(msg *Message) { msg.Pending = false },
	} {
		t.Run(name, func(t *testing.T) {
			x, y := unsentMsg("X", 6), unsentMsg("Y", 6)
			state(&x)
			state(&y)
			m := unsentModel(t, x, y)
			m = page(t, m, middle)
			wantLoaded(t, m, "bd")
			m = page(t, m, oldest)
			wantLoaded(t, m, "ab")
			m = page(t, m, latest)
			wantLoaded(t, m, "deXY")
			m = page(t, m, latest)
			wantLoaded(t, m, "deXY")
			if got := m.currentMessages()[2]; got.Pending != x.Pending || got.Failed != x.Failed {
				t.Errorf("back as pending %v, failed %v", got.Pending, got.Failed)
			}
		})
	}
}

// TestUnsentShownInItsPlace: an unsent message shows where the history of
// its time is loaded.
func TestUnsentShownInItsPlace(t *testing.T) {
	m := unsentModel(t, unsentMsg("X", 3))
	m = page(t, m, latest)
	wantLoaded(t, m, "de")
	m = page(t, m, middle)
	wantLoaded(t, m, "bXd")
	m = page(t, m, oldest)
	wantLoaded(t, m, "ab")
	m = page(t, m, HistoryWindowMsg{From: previewed, Messages: []Message{stored("d", 4)}})
	wantLoaded(t, m, "Xd")
}

// TestUnsentTrimmedOff: an unsent message pushed out by newer ones is there
// again once its time is.
func TestUnsentTrimmedOff(t *testing.T) {
	m := unsentModel(t)
	m.maxMessagesPerChat = 3
	m.appendAndTrim(0, 0, unsentMsg("X", 6))
	for at, id := range map[int64]string{7: "g", 8: "h", 9: "i"} {
		m = run(t, m, IncomingMessageMsg{From: previewed, Message: stored(id, at)})
	}
	wantLoaded(t, m, "ghi")
	if got := previewedChat(t, m).HistoryBefore; got != 2 {
		t.Errorf("%d older messages counted, want d and e", got)
	}
	m = page(t, m, HistoryWindowMsg{From: previewed, HasOlder: true, HasNewer: true, Messages: []Message{stored("e", 5), stored("g", 7)}})
	wantLoaded(t, m, "eXg")
}

// TestUnsentChangedWhileReadingOlder: what becomes of an unsent message
// while older ones are read holds once back at the latest.
func TestUnsentChangedWhileReadingOlder(t *testing.T) {
	sent := stored("X", 6)
	sent.IsMe, sent.LocalID = true, "lX"
	withSent := latest
	withSent.Messages = append(append([]Message(nil), latest.Messages...), stored("X", 6))
	file := unsentMsg("[queued: f.png]", 6)
	file.LocalID, file.PendingAttachmentPaths = "lf", []string{"/tmp/f.png"}

	for name, tc := range map[string]struct {
		own     Message
		msg     Msg
		window  HistoryWindowMsg
		want    string
		preview string
		failed  bool
	}{
		"sent":            {unsentMsg("X", 6), MessageSendResolvedMsg{To: previewed, LocalID: "lX", ID: "X"}, withSent, "deX", "X", false},
		"sent, broadcast": {unsentMsg("X", 6), IncomingMessageMsg{From: previewed, Message: sent}, withSent, "deX", "X", false},
		"answered":        {unsentMsg("X", 6), textSentMsg{to: previewed, localID: "lX", id: "X"}, withSent, "deX", "X", false},
		"refused":         {unsentMsg("X", 6), textSentMsg{to: previewed, localID: "lX", err: errors.New("refused")}, latest, "deX", "X", true},
		"file refused":    {file, MessageSendResolvedMsg{To: previewed, LocalID: "lf", Err: "refused"}, latest, "de[failed: f.png]", "[failed: f.png]", true},
		"file sent":       {file, fileSent, latest, "de", "[queued: f.png]", false},
		"file failed":     {file, fileFailed, latest, "de[failed: f.png]", "[failed: f.png]", true},
		"deleted":         {unsentMsg("X", 6), OutboxDeletedMsg{To: previewed, LocalID: "lX"}, latest, "de", "X", false},
	} {
		t.Run(name, func(t *testing.T) {
			m := unsentModel(t, tc.own)
			m = page(t, m, oldest)
			m = run(t, m, tc.msg)
			if got := previewedChat(t, m).LastMessage; got != tc.preview {
				t.Errorf("previewed %q, want %q", got, tc.preview)
			}
			m = page(t, m, tc.window)
			wantLoaded(t, m, tc.want)
			msgs := m.currentMessages()
			if got := msgs[len(msgs)-1].Failed; got != tc.failed {
				t.Errorf("last failed %v, want %v", got, tc.failed)
			}
		})
	}
}

// TestOlderUnsentLeavesPreview: one that failed isn't previewed over the
// chat's newest message.
func TestOlderUnsentLeavesPreview(t *testing.T) {
	file := unsentMsg("[queued: f.png]", 3)
	file.PendingAttachmentPaths = []string{"/tmp/f.png"}
	m := page(t, unsentModel(t), latest)
	m.setAside(chatKey{0, previewed}, []Message{file})
	m = run(t, m, MessageSendResolvedMsg{To: previewed, LocalID: file.LocalID, Err: "refused"})
	if got := previewedChat(t, m).LastMessage; got != "e" {
		t.Errorf("previewed %q, want the newest", got)
	}
	m = page(t, m, middle)
	wantLoaded(t, m, "b[failed: f.png]d")
}

// TestSentLeavesPlaceToStoredCopy: a queued message whose stored copy a
// window brought before the news of it isn't shown twice.
func TestSentLeavesPlaceToStoredCopy(t *testing.T) {
	m := unsentModel(t, unsentMsg("X", 6))
	withSent := latest
	withSent.Messages = append(append([]Message(nil), latest.Messages...), stored("X", 6))
	m = page(t, m, withSent)
	m = run(t, m, MessageSendResolvedMsg{To: previewed, LocalID: "lX", ID: "X"})
	wantLoaded(t, m, "deX")
}

// TestUnsentKeptPerChat: an unsent message is its own chat's, and goes with
// its account.
func TestUnsentKeptPerChat(t *testing.T) {
	const carol = "carol@example.test"
	m := unsentModel(t, unsentMsg("X", 6))
	m.accounts[0].Chats = append(m.accounts[0].Chats, Chat{Address: carol})
	m = page(t, m, oldest)
	other := latest
	other.From = carol
	m = page(t, m, other)
	if got := contents(m.accounts[0].Messages[m.chatIndexByAddress(0, carol)]); got != "de" {
		t.Errorf("carol's chat has %q", got)
	}
	account := Account{Chats: []Chat{{Address: previewed}}}
	for name, msg := range map[string]Msg{
		"connected": AccountConnectedMsg{Account: account},
		"snapshot":  AccountsSnapshotMsg{Accounts: []Account{account}},
	} {
		t.Run(name, func(t *testing.T) {
			m := page(t, unsentModel(t, unsentMsg("X", 6)), oldest)
			m = page(t, run(t, m, msg), latest)
			wantLoaded(t, m, "de")
		})
	}
	m = run(t, m, AccountRemovedMsg{})
	if len(m.unsent) != 0 {
		t.Errorf("kept %v of a removed account", m.unsent)
	}
}

// TestRetryQueuedOutlivesPaging: a stored message that failed, sent again
// while offline, is the outbox's: the history no longer brings it.
func TestRetryQueuedOutlivesPaging(t *testing.T) {
	m := unsentModel(t)
	failed := stored("X", 6)
	failed.IsMe, failed.Failed = true, true
	m.appendAndTrim(0, 0, failed)
	m.selectedMsg = 2
	m.actionRetryMessage()
	localID := m.currentMessages()[2].LocalID
	m = run(t, m, textSentMsg{to: previewed, localID: localID, err: ErrQueued, supersedes: "X"})
	m = page(t, m, oldest, latest)
	wantLoaded(t, m, "deX")
	if msgs := m.currentMessages(); !msgs[len(msgs)-1].Pending {
		t.Error("not shown as queued")
	}
}
