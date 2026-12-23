package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/jim-ww/kage/ui/rowlist"
)

// newEditTestModel builds a chat of three messages - two from Bob, then one
// of ours - already at the message cap, so the next arrival trims the oldest
// off the front and renumbers everything left.
func newEditTestModel(t *testing.T, sender Daemon) Model {
	t.Helper()
	m := newTestModelWithSender(sender, nil)
	m.maxMessagesPerChat = 3
	chat := Chat{Name: "Bob", Address: "bob@example.test"}
	base := time.Now()
	m.accounts = []Account{{
		Chats: []Chat{chat},
		Messages: map[int][]Message{
			0: {
				{ID: "a", Author: "Bob", Content: "one", SentAt: base},
				{ID: "b", Author: "Bob", Content: "two", SentAt: base.Add(time.Second)},
				{ID: "mine", Author: "me", IsMe: true, Content: "helo", SentAt: base.Add(2 * time.Second)},
			},
		},
	}}
	if cmd := m.chats.SetItems([]rowlist.Item{chat}); cmd != nil {
		_ = cmd()
	}
	m.selectedView = viewChat
	m.selectedMsg = 2
	return m
}

func incomingFrom(bob string, at time.Time) IncomingMessageMsg {
	return IncomingMessageMsg{
		AccountIdx: 0, From: "bob@example.test",
		Message: Message{ID: bob, Author: "Bob", Content: "hi", SentAt: at},
	}
}

// TestEditSavesToTheRightMessageAfterIncomingTrim covers the reported flow:
// start editing your last message, the other side sends one while you type,
// hit save. The arrival trims the oldest message off the front of a chat
// that's at maxMessagesPerChat, so every remaining message shifts down one -
// and an edit target remembered as an index then names the message that slid
// into its place. It used to rewrite that neighbour (here, the peer's
// just-arrived message) and send a XEP-0308 correction carrying the peer's
// own stanza ID, leaving the message actually being edited untouched.
func TestEditSavesToTheRightMessageAfterIncomingTrim(t *testing.T) {
	sender := &fakeFileSender{}
	m := newEditTestModel(t, sender)

	_ = m.actionEditMessage()
	if m.editingMsg.empty() {
		t.Fatal("actionEditMessage did not start an edit")
	}

	updated, _, handled := m.handleEventMsg(incomingFrom("theirs", time.Now().Add(time.Hour)))
	if !handled {
		t.Fatal("IncomingMessageMsg was not handled")
	}
	m = updated

	m.input.SetValue("hello")
	runCmds(m.sendCurrentInput()) // the correction goes out in the background

	msgs := m.accounts[0].Messages[0]
	if len(msgs) != 3 || msgs[0].ID != "b" { // "a" trimmed off the front
		t.Fatalf("unexpected messages after trim: %+v", msgs)
	}
	mine := msgs[messageIndexByID(msgs, "mine")]
	if mine.Content != "hello" || !mine.Edited {
		t.Fatalf("edit was not applied to our own message: content=%q edited=%v", mine.Content, mine.Edited)
	}
	theirs := msgs[messageIndexByID(msgs, "theirs")]
	if theirs.Content != "hi" || theirs.Edited {
		t.Fatalf("edit leaked onto the peer's message: content=%q edited=%v", theirs.Content, theirs.Edited)
	}
	if len(sender.sendCalls) != 1 {
		t.Fatalf("want exactly one Send call for the correction, got %#v", sender.sendCalls)
	}
	if got := sender.sendCalls[0].opts.ReplaceID; got != "mine" {
		t.Fatalf("correction ReplaceID = %q, want %q", got, "mine")
	}
	if !m.editingMsg.empty() {
		t.Fatal("edit state not cleared after saving")
	}
}

// TestEditOfMessageGoneFromWindowIsNotSavedElsewhere covers the other way the
// target can move: it's no longer in the loaded slice at all. The edit has
// nowhere to go, and must not be written onto whatever occupies its old
// position.
func TestEditOfMessageGoneFromWindowIsNotSavedElsewhere(t *testing.T) {
	sender := &fakeFileSender{}
	m := newEditTestModel(t, sender)

	_ = m.actionEditMessage()

	// A history window reload lands a window that no longer holds our message.
	base := time.Now()
	updated, _, handled := m.handleEventMsg(HistoryWindowMsg{
		AccountIdx: 0, From: "bob@example.test",
		Messages: []Message{
			{ID: "x", Author: "Bob", Content: "older one", SentAt: base.Add(-2 * time.Hour)},
			{ID: "y", Author: "Bob", Content: "older two", SentAt: base.Add(-time.Hour)},
		},
		HasNewer: true,
	})
	if !handled {
		t.Fatal("HistoryWindowMsg was not handled")
	}
	m = updated

	m.input.SetValue("hello")
	runCmds(m.sendCurrentInput()) // the correction goes out in the background

	for _, mm := range m.accounts[0].Messages[0] {
		if mm.Content == "hello" || mm.Edited {
			t.Fatalf("edit was written onto an unrelated message: %+v", mm)
		}
	}
	if len(sender.sendCalls) != 0 {
		t.Fatalf("no correction should have been sent, got %#v", sender.sendCalls)
	}
	if !m.editingMsg.empty() {
		t.Fatal("edit state not cleared")
	}
}

// TestEditOlderOwnMessage covers editing a selected own message that isn't
// the last one we sent: the correction targets it, not the newest.
func TestEditOlderOwnMessage(t *testing.T) {
	sender := &fakeFileSender{}
	m := newEditTestModel(t, sender)
	msgs := m.accounts[0].Messages[0]
	msgs = append(msgs, Message{ID: "newer", Author: "me", IsMe: true, Content: "later", SentAt: time.Now().Add(time.Minute)})
	m.accounts[0].Messages[0] = msgs
	m.selectedMsg = 2

	if !m.canEdit(m.currentMessages()) {
		t.Fatal("canEdit rejected an older own message")
	}
	_ = m.actionEditMessage()
	m.input.SetValue("hello")
	runCmds(m.sendCurrentInput()) // the correction goes out in the background

	msgs = m.accounts[0].Messages[0]
	if got := msgs[messageIndexByID(msgs, "mine")]; got.Content != "hello" || !got.Edited {
		t.Fatalf("older message not edited: %+v", got)
	}
	if got := msgs[messageIndexByID(msgs, "newer")]; got.Content != "later" || got.Edited {
		t.Fatalf("newer message changed: %+v", got)
	}
	if len(sender.sendCalls) != 1 || sender.sendCalls[0].opts.ReplaceID != "mine" {
		t.Fatalf("want one correction for %q, got %#v", "mine", sender.sendCalls)
	}
}

// TestEditFallsBackToLastOwnWhenPeerSelected keeps ctrl+e working from the
// compose box when the selection sits on the peer's message.
func TestEditFallsBackToLastOwnWhenPeerSelected(t *testing.T) {
	m := newEditTestModel(t, &fakeFileSender{})
	m.selectedMsg = 1
	_ = m.actionEditMessage()
	if m.editingMsg != refMessage(m.currentMessages()[2]) {
		t.Fatalf("edit target = %+v, want last own message", m.editingMsg)
	}
}

// TestEditGrowsComposeBoxToLongMessage: editing a long message shows more
// than the usual compose cap, and the box shrinks back when the edit ends.
func TestEditGrowsComposeBoxToLongMessage(t *testing.T) {
	m := newEditTestModel(t, &fakeFileSender{})
	m.termHeight, m.height = 40, 40
	long := strings.TrimSuffix(strings.Repeat("line\n", 15), "\n")
	m.accounts[0].Messages[0][2].Content = long

	_ = m.actionEditMessage()
	if got := m.input.Height(); got <= inputMaxHeight {
		t.Fatalf("edit box height %d, want more than %d", got, inputMaxHeight)
	}
	m.cancelPending()
	if got := m.input.Height(); got != 1 {
		t.Fatalf("height after cancel %d, want 1", got)
	}
}

func TestEditMaxHeightConfig(t *testing.T) {
	m := newEditTestModel(t, &fakeFileSender{})
	m.termHeight, m.height = 40, 40
	m.editMaxHeight = 8
	m.accounts[0].Messages[0][2].Content = strings.TrimSuffix(strings.Repeat("line\n", 30), "\n")

	_ = m.actionEditMessage()
	if got := m.input.Height(); got != 8 {
		t.Fatalf("edit box height %d, want 8", got)
	}
}

// TestEditShowsHint: an edit is told apart from a new message by a hint
// line above the compose box, gone once the edit ends.
func TestEditShowsHint(t *testing.T) {
	m := newEditTestModel(t, &fakeFileSender{})
	base := m.inputAreaHeight()

	_ = m.actionEditMessage()
	m.setComposeValue("draft")
	if hint := m.inputHint(); !strings.Contains(hint, "editing") || !strings.Contains(hint, "helo") {
		t.Fatalf("hint while editing = %q", hint)
	}
	if got := m.inputAreaHeight(); got != base+1 {
		t.Fatalf("input area height %d, want %d", got, base+1)
	}
	m.cancelPending()
	if hint := m.inputHint(); hint != "" {
		t.Fatalf("hint after cancel = %q", hint)
	}
}

// TestEditOfReplyKeepsReply checks the correction of a reply is sent as
// the reply again, quote and all (XEP-0308 §5), from the snapshot when the
// replied-to message isn't loaded.
func TestEditOfReplyKeepsReply(t *testing.T) {
	for _, tc := range []struct {
		name       string
		replyTo    string
		wantAuthor string
		wantBody   string
	}{
		{"loaded target", "b", "Bob", "two"},
		{"target gone", "gone", "Carol", "old words"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sender := &fakeFileSender{}
			m := newEditTestModel(t, sender)
			mine := &m.accounts[0].Messages[0][2]
			mine.ReplyToID, mine.QuotedAuthor, mine.QuotedPreview = tc.replyTo, "Carol", "old words"

			_ = m.actionEditMessage()
			m.input.SetValue("hello")
			runCmds(m.sendCurrentInput())

			if len(sender.sendCalls) != 1 {
				t.Fatalf("send calls = %#v", sender.sendCalls)
			}
			opts := sender.sendCalls[0].opts
			if opts.ReplaceID != "mine" || opts.ReplyToID != tc.replyTo || opts.QuotedAuthor != tc.wantAuthor || opts.QuotedBody != tc.wantBody {
				t.Errorf("opts = %+v, want a correction of mine replying to %s, quoting %s: %q", opts, tc.replyTo, tc.wantAuthor, tc.wantBody)
			}
		})
	}
}
