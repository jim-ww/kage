package ui

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var (
	fileURL    = "https://x.test/f.png"
	fileSent   = ComposedSendResultMsg{To: previewed, Messages: []SentMessage{{ID: "f", LocalID: "lf", Content: fileURL, Attachments: []string{fileURL}}}}
	fileQueued = ComposedSendResultMsg{To: previewed, Queued: true, QueuedLocalID: "lf", QueuedPath: "/tmp/f.png"}
	fileFailed = ComposedSendResultMsg{To: previewed, Err: errors.New("refused"), FailedLocalID: "lf", FailedPaths: []string{"/tmp/f.png"}}
)

// olderModel is bob's chat open on messages from long ago, newer ones not
// loaded, with loader giving the latest.
func olderModel() (Model, *replayLoader) {
	at := func(n int64) time.Time { return time.Unix(n, 0) }
	loader := &replayLoader{fakeSuccessSender: &fakeSuccessSender{}, reply: HistoryWindowMsg{
		From: previewed, HasOlder: true, Messages: []Message{{ID: "z", StoreID: 9, Content: "z", SentAt: at(9)}},
	}}
	m := newTestModelWithMessages([]Message{{ID: "a", StoreID: 1, Content: "a", SentAt: at(1)}, {ID: "b", StoreID: 2, Content: "b", SentAt: at(2)}}, loader)
	m.accounts[0].HistoryNewer = map[int]bool{0: true}
	m.accounts[0].Chats[0].LastMessage = "z"
	return m, loader
}

// TestFileSentWhileReadingOlder: a file whose upload ends while older
// messages are read isn't put among them, nor is the view moved.
func TestFileSentWhileReadingOlder(t *testing.T) {
	for name, msg := range map[string]Msg{
		"batch":  fileSent,
		"single": FileSendResultMsg{To: previewed, Path: "/tmp/f.png", URL: fileURL, ID: "f"},
	} {
		t.Run(name, func(t *testing.T) {
			m, loader := olderModel()
			m = run(t, m, msg)
			if got := contents(m.currentMessages()); got != "ab" {
				t.Errorf("loaded %q, want ab as before", got)
			}
			if m.selectedMsg != 0 || loader.calls != 0 {
				t.Errorf("selected %d, %d loads: want the view left alone", m.selectedMsg, loader.calls)
			}
		})
	}
}

// TestFileUnsentWhileReadingOlder: a file that failed or was queued while
// older messages are read takes the user to it, after the newest.
func TestFileUnsentWhileReadingOlder(t *testing.T) {
	for msg, want := range map[*ComposedSendResultMsg]string{&fileFailed: "[failed: f.png]", &fileQueued: "[queued: f.png]"} {
		t.Run(want, func(t *testing.T) {
			m, _ := olderModel()
			next, cmd := m.Update(*msg)
			m = next.(Model)
			if got := previewedChat(t, m).LastMessage; got != want {
				t.Errorf("the chat list previews %q, want %q", got, want)
			}
			window, ok := findMsg[HistoryWindowMsg](cmd)
			if !ok {
				t.Fatal("the newest messages aren't loaded")
			}
			m = run(t, m, window)
			if got := contents(m.currentMessages()); got != "z"+want {
				t.Errorf("loaded %q, want the newest and the file", got)
			}
			if m.selectedMsg != 1 || previewedChat(t, m).LastMessage != want {
				t.Errorf("selected %d, previewed %q; want the file", m.selectedMsg, previewedChat(t, m).LastMessage)
			}
		})
	}
}

// TestFileUnsentUnderQuestion: a question about an older message isn't
// pulled from under the user by a file that failed.
func TestFileUnsentUnderQuestion(t *testing.T) {
	m, loader := olderModel()
	m.actionDeleteMessage()
	if !m.modals.Open() {
		t.Fatal("no question is open")
	}
	m = run(t, m, fileFailed)
	if loader.calls != 0 || m.selectedMsg != 0 {
		t.Errorf("%d loads, selected %d; want the view left alone", loader.calls, m.selectedMsg)
	}
}

// TestFileUnsentInAnotherChat: a file that failed in a chat left on older
// messages is previewed, and there once the chat is opened.
func TestFileUnsentInAnotherChat(t *testing.T) {
	m, _ := olderModel()
	m.accounts[0].Chats = append(m.accounts[0].Chats, Chat{Address: "carol@example.test"})
	m.chats.SetItems(chatItems(m.accounts[0].Chats))
	m.chats.SelectItem(1)
	m = run(t, m, fileFailed)
	if got := previewedChat(t, m).LastMessage; got != "[failed: f.png]" {
		t.Errorf("previewed %q", got)
	}
	if m.selectedAddress() != "carol@example.test" {
		t.Fatalf("now in %s", m.selectedAddress())
	}
	m.chats.SelectItem(m.chatIndexByAddress(0, previewed))
	next, cmd := m.openCurrentChat()
	window, ok := findMsg[HistoryWindowMsg](cmd)
	if !ok {
		t.Fatal("the newest messages aren't loaded")
	}
	m = run(t, next.(Model), window)
	if got := contents(m.currentMessages()); got != "z[failed: f.png]" {
		t.Errorf("loaded %q, want the newest and the file", got)
	}
}

// TestRetriedFileStaysOne: however sending a failed file again goes, it's
// the one message, where it was, and still the reply it is.
func TestRetriedFileStaysOne(t *testing.T) {
	retry := func(msg ComposedSendResultMsg) ComposedSendResultMsg {
		msg.RetryOfLocalID, msg.ReplyToID, msg.QuotedAuthor, msg.QuotedPreview = "lf", "gone", "Bob", "what bob said"
		return msg
	}
	for name, tc := range map[string]struct {
		msgs []Msg
		want string
	}{
		"failed again": {[]Msg{retry(fileFailed)}, "[failed: f.png]"},
		"queued":       {[]Msg{retry(fileQueued)}, "[queued: f.png]"},
		"sent":         {[]Msg{retry(fileSent)}, fileURL},
		"sent, its broadcast first": {[]Msg{
			IncomingMessageMsg{From: previewed, Message: Message{ID: "f", LocalID: "lf", StoreID: 7, IsMe: true, Content: fileURL, SentAt: time.Unix(5, 0)}}, retry(fileSent),
		}, fileURL},
	} {
		t.Run(name, func(t *testing.T) {
			m := newTestModelWithMessages(nil, &fakeSuccessSender{})
			first := fileFailed
			first.ReplyToID, first.QuotedAuthor, first.QuotedPreview = "gone", "Bob", "what bob said"
			m = run(t, m, first)
			for _, msg := range tc.msgs {
				m = run(t, m, msg)
			}
			msgs := m.currentMessages()
			if len(msgs) != 1 || msgs[0].Content != tc.want {
				t.Fatalf("shown %q (%d messages), want %q alone", contents(msgs), len(msgs), tc.want)
			}
			if msgs[0].ReplyToID != "gone" || msgs[0].QuotedPreview != "what bob said" {
				t.Errorf("a reply to %q, quoting %q", msgs[0].ReplyToID, msgs[0].QuotedPreview)
			}
			if name == "sent, its broadcast first" && (msgs[0].ID != "f" || msgs[0].StoreID != 7 || !msgs[0].SentAt.Equal(time.Unix(5, 0))) {
				t.Errorf("ID %q, row %d, sent at %v: want it as stored", msgs[0].ID, msgs[0].StoreID, msgs[0].SentAt)
			}
			if sent := tc.want == fileURL; msgs[0].Encrypted != sent {
				t.Errorf("encrypted: %v, want %v", msgs[0].Encrypted, sent)
			}
		})
	}
}

// TestRetryKeepsReply: a failed reply sent again quotes what it replies to
// though that isn't loaded.
func TestRetryKeepsReply(t *testing.T) {
	failed := Message{LocalID: "lf", IsMe: true, Failed: true, Content: "hi", ReplyToID: "gone", QuotedAuthor: "Bob", QuotedPreview: "what bob said"}
	file := failed
	file.PendingAttachmentPaths = []string{"/tmp/f.png"}
	for name, msg := range map[string]Message{"text": failed, "file": file} {
		t.Run(name, func(t *testing.T) {
			sender := &fakeFileSender{sendIDs: []string{"id"}}
			m := newTestModelWithMessages([]Message{msg}, sender)
			runCmds(m.actionRetryMessage())
			if len(sender.sendCalls) != 1 {
				t.Fatalf("sent %d times, want once", len(sender.sendCalls))
			}
			if opts := sender.sendCalls[0].opts; opts.ReplyToID != "gone" || opts.QuotedAuthor != "Bob" || opts.QuotedBody != "what bob said" {
				t.Errorf("sent as a reply to %q, quoting %q: %q", opts.ReplyToID, opts.QuotedAuthor, opts.QuotedBody)
			}
		})
	}
}

// TestFileResultWithoutItsChat: how sending went is said though the chat is
// gone meanwhile.
func TestFileResultWithoutItsChat(t *testing.T) {
	partly := fileSent
	partly.Err = errors.New("refused")
	for want, msg := range map[string]ComposedSendResultMsg{"message sent": fileSent, "refused": partly, "attachment queued": fileQueued} {
		m := newTestModelWithMessages(nil, &fakeSuccessSender{})
		msg.To = "gone@example.test"
		if m = run(t, m, msg); !strings.Contains(m.noticeText, want) {
			t.Errorf("notice %q, want %q", m.noticeText, want)
		}
	}
}

// TestPlacedAboveKeepsMarks: a message placed above others, or moved past
// them once its time is known, leaves the flash and the last click on theirs.
func TestPlacedAboveKeepsMarks(t *testing.T) {
	at := func(n int64) time.Time { return time.Unix(n, 0) }
	for name, tc := range map[string]struct {
		msg  Message
		want int
	}{
		"placed": {Message{ID: "x", Content: "x", SentAt: at(1)}, 2},
		"moved":  {Message{ID: "a", Content: "a", SentAt: at(9)}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			m := newTestModelWithMessages([]Message{{ID: "a", Content: "a", SentAt: at(1)}, {ID: "b", Content: "b", SentAt: at(3)}}, nil)
			m.flashMsgIdx, m.lastClickedMsgIdx = 1, 1
			m = run(t, m, IncomingMessageMsg{From: previewed, Message: tc.msg})
			if m.flashMsgIdx != tc.want || m.lastClickedMsgIdx != tc.want || m.currentMessages()[tc.want].ID != "b" {
				t.Errorf("flashed %d, clicked %d in %q; want both on b", m.flashMsgIdx, m.lastClickedMsgIdx, contents(m.currentMessages()))
			}
		})
	}
}
