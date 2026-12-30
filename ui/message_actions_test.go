package ui

import (
	"errors"
	"strings"
	"testing"

	"github.com/jim-ww/kage/ui/rowlist"
)

var errTestSend = errors.New("simulated send failure")

type fakeSuccessSender struct{ stubDaemon }

func (f *fakeSuccessSender) Send(int, string, string, SendOptions) (string, error) {
	return "msg-id", nil
}
func (f *fakeSuccessSender) SetTyping(int, string, Typing) error     { return nil }
func (f *fakeSuccessSender) MarkRetracted(int, string, string) error { return nil }
func (f *fakeSuccessSender) DeleteQueued(int, string) error          { return nil }
func (f *fakeSuccessSender) PurgeMessage(int, string, string) error  { return nil }

// fakeErrSender always fails/queues Send with a fixed err, for exercising
// sendCurrentInput's non-success paths.
type fakeErrSender struct {
	stubDaemon
	err error
}

func (f *fakeErrSender) Send(int, string, string, SendOptions) (string, error) { return "", f.err }
func (f *fakeErrSender) SetTyping(int, string, Typing) error                   { return nil }
func (f *fakeErrSender) MarkRetracted(int, string, string) error               { return nil }
func (f *fakeErrSender) DeleteQueued(int, string) error                        { return nil }
func (f *fakeErrSender) PurgeMessage(int, string, string) error                { return nil }

// fakeDeleteQueuedSender records every DeleteQueued call, for verifying
// Ctrl+Shift+D on a Pending message goes through the sender rather than
// just quietly disappearing from the local view.
type fakeDeleteQueuedSender struct {
	stubDaemon
	lastAccountIdx int
	lastLocalID    string
	calls          int
	err            error
}

func (f *fakeDeleteQueuedSender) Send(int, string, string, SendOptions) (string, error) {
	return "", nil
}
func (f *fakeDeleteQueuedSender) SetTyping(int, string, Typing) error     { return nil }
func (f *fakeDeleteQueuedSender) MarkRetracted(int, string, string) error { return nil }
func (f *fakeDeleteQueuedSender) PurgeMessage(int, string, string) error  { return nil }
func (f *fakeDeleteQueuedSender) DeleteQueued(accountIdx int, localID string) error {
	f.calls++
	f.lastAccountIdx, f.lastLocalID = accountIdx, localID
	return f.err
}

// TestDeleteUnsentMessageRemovesItOutright checks that confirming a delete
// (Ctrl+Shift+D, then y) on a still-Pending or a Failed message - both never
// actually sent, both backed by an outbox row - calls
// Daemon.DeleteQueued and removes the message from local history
// entirely, unlike a normal delete, which only flags Retracted and keeps
// the row: a message that was never actually sent has no server-side copy
// worth preserving a record of.
func TestDeleteUnsentMessageRemovesItOutright(t *testing.T) {
	for _, tt := range []struct {
		name   string
		target Message
	}{
		{"pending", Message{Author: "me", Content: "queued reply", IsMe: true, Pending: true, LocalID: "local-1"}},
		{"failed", Message{Author: "me", Content: "failed reply", IsMe: true, Failed: true, LocalID: "local-1"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			sender := &fakeDeleteQueuedSender{}
			m := newTestModelWithSender(sender, nil)
			m.selectedView = viewChat
			chat := Chat{Address: "bob@example.test"}
			msgs := []Message{{Author: "Bob", Content: "hi"}, tt.target}
			m.accounts = []Account{{Chats: []Chat{chat}, Messages: map[int][]Message{0: msgs}}}
			if cmd := m.chats.SetItems([]rowlist.Item{chat}); cmd != nil {
				_ = cmd()
			}
			m.selectedMsg = 1
			m.actionDeleteMessage()
			if modalTitle(m) != "Delete message?" {
				t.Fatalf("delete opened %q, want the delete confirmation", modalTitle(m))
			}

			next, _ := m.Update(keyCode('y'))
			m = next.(Model)

			if sender.calls != 1 {
				t.Fatalf("DeleteQueued calls = %d, want 1", sender.calls)
			}
			if sender.lastLocalID != "local-1" {
				t.Errorf("DeleteQueued LocalID = %q, want %q", sender.lastLocalID, "local-1")
			}

			got := m.currentMessages()
			if len(got) != 1 {
				t.Fatalf("currentMessages() has %d entries, want 1 (unsent message removed outright)", len(got))
			}
			if got[0].Content != "hi" {
				t.Errorf("remaining message = %+v, want the other (already-sent) one", got[0])
			}
			if m.modals.Open() {
				t.Error("the confirmation stayed open after y")
			}
		})
	}
}

// TestSendCurrentInputMarksQueuedPending guards against a queued (offline)
// send being locally echoed as if fully delivered - Daemon.Send
// returning ErrQueued must leave the message visibly Pending (not encrypted,
// not carrying a real ID) until MessageSendResolvedMsg reconciles it, never
// indistinguishable from an actually-sent message.
func TestSendCurrentInputMarksQueuedPending(t *testing.T) {
	m := newTestModelWithSender(&fakeErrSender{err: ErrQueued}, nil)
	chat := Chat{Address: "bob@example.test", EncryptionMode: "omemo-v1"}
	m.accounts = []Account{{Chats: []Chat{chat}, Messages: map[int][]Message{}}}
	if cmd := m.chats.SetItems([]rowlist.Item{chat}); cmd != nil {
		_ = cmd()
	}
	m.chats.Select(0)
	m.input.SetValue("hello")

	m, _, _ = settleSends(t, m, m.sendCurrentInput())

	msgs := m.currentMessages()
	if len(msgs) != 1 {
		t.Fatalf("currentMessages() has %d entries, want 1", len(msgs))
	}
	got := msgs[0]
	if !got.Pending {
		t.Error("Pending = false, want true for a queued send")
	}
	if got.Failed {
		t.Error("Failed = true, want false for a queued (not failed) send")
	}
	if got.ID != "" {
		t.Errorf("ID = %q, want empty until MessageSendResolvedMsg reports the real one", got.ID)
	}
	if got.Encrypted {
		t.Error("Encrypted = true, want false - the message hasn't actually been sent/encrypted yet")
	}
	if got.LocalID == "" {
		t.Error("LocalID is empty, want a correlation key for MessageSendResolvedMsg to find this message again")
	}
}

// TestQueuedAnswerAfterOutcome: a queued message's outcome can get here
// before the answer that it was queued, which then changes nothing.
func TestQueuedAnswerAfterOutcome(t *testing.T) {
	const bob = "bob@example.test"
	for name, outcome := range map[string]MessageSendResolvedMsg{
		"sent":   {To: bob, LocalID: "l1", ID: "id1"},
		"failed": {To: bob, LocalID: "l1", Err: "no"},
	} {
		t.Run(name, func(t *testing.T) {
			m := modelWithChat(&fakeErrSender{})
			m.setCurrentMessages([]Message{{IsMe: true, LocalID: "l1", Content: "hi"}})
			m, _, _ = m.handleEventMsg(outcome)
			notice := m.noticeText
			m, _, _ = m.handleEventMsg(textSentMsg{to: bob, localID: "l1", err: ErrQueued})
			if m.noticeText != notice {
				t.Errorf("notice %q, want %q as before", m.noticeText, notice)
			}
			got := m.currentMessages()[0]
			if got.Pending || got.ID != outcome.ID || got.Failed != (outcome.Err != "") {
				t.Errorf("message = %+v, want it as it turned out", got)
			}
		})
	}
}

// TestDeleteRefusedKeepsMessage: a queued message that can't be deleted any
// more stays on the screen.
func TestDeleteRefusedKeepsMessage(t *testing.T) {
	m := modelWithChat(&fakeDeleteQueuedSender{err: errors.New("it's being sent already")})
	m.setCurrentMessages([]Message{{IsMe: true, LocalID: "l1", Content: "hi", Pending: true}})
	m.selectedMsg = 0
	m.deleteSelectedMessage()
	if got := m.currentMessages(); len(got) != 1 {
		t.Errorf("%d messages, want it kept", len(got))
	}
}

// TestQueuedChangeNotice: an edit, reaction or deletion that was queued
// isn't said to have failed, and one that fails later is.
func TestQueuedChangeNotice(t *testing.T) {
	m := modelWithChat(&fakeErrSender{})
	m, _, _ = m.handleEventMsg(changeSentMsg{what: "edit", err: ErrQueued})
	if m.noticeText != "edit queued" {
		t.Errorf("queued: %q", m.noticeText)
	}
	m, _, _ = m.handleEventMsg(MessageSendResolvedMsg{To: "bob@example.test", Err: "no device is trusted"})
	if !strings.Contains(m.noticeText, "no device is trusted") {
		t.Errorf("failed: %q", m.noticeText)
	}
}

// TestMessageSendResolvedReconcilesPendingMessage checks that a
// MessageSendResolvedMsg (adapter.flushOutbox actually attempting a queued
// send) finds the right placeholder by LocalID and clears Pending, filling
// in the real ID on success or flipping to Failed on error - the queued send
// must never leave the placeholder permanently stuck showing Pending once
// its outcome is actually known.
func TestMessageSendResolvedReconcilesPendingMessage(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		m := newTestModelWithSender(&fakeErrSender{err: ErrQueued}, nil)
		chat := Chat{Address: "bob@example.test"}
		m.accounts = []Account{{Chats: []Chat{chat}, Messages: map[int][]Message{}}}
		if cmd := m.chats.SetItems([]rowlist.Item{chat}); cmd != nil {
			_ = cmd()
		}
		m.chats.Select(0)
		m.input.SetValue("hello")
		m.sendCurrentInput()
		localID := m.currentMessages()[0].LocalID

		next, _, handled := m.handleEventMsg(MessageSendResolvedMsg{
			AccountIdx: m.currentAccount,
			To:         chat.Address,
			LocalID:    localID,
			ID:         "real-stanza-id",
			Encrypted:  true,
			EncMethod:  "omemo-v1",
		})
		if !handled {
			t.Fatal("MessageSendResolvedMsg was not handled")
		}
		m = next

		got := m.currentMessages()[0]
		if got.Pending {
			t.Error("Pending = true after resolution, want false")
		}
		if got.ID != "real-stanza-id" {
			t.Errorf("ID = %q, want %q", got.ID, "real-stanza-id")
		}
		if !got.Encrypted || got.EncMethod != "omemo-v1" {
			t.Errorf("Encrypted/EncMethod = %v/%q, want true/omemo-v1", got.Encrypted, got.EncMethod)
		}
	})

	t.Run("failure", func(t *testing.T) {
		m := newTestModelWithSender(&fakeErrSender{err: ErrQueued}, nil)
		chat := Chat{Address: "bob@example.test"}
		m.accounts = []Account{{Chats: []Chat{chat}, Messages: map[int][]Message{}}}
		if cmd := m.chats.SetItems([]rowlist.Item{chat}); cmd != nil {
			_ = cmd()
		}
		m.chats.Select(0)
		m.input.SetValue("hello")
		m.sendCurrentInput()
		localID := m.currentMessages()[0].LocalID

		next, cmd, handled := m.handleEventMsg(MessageSendResolvedMsg{
			AccountIdx: m.currentAccount,
			To:         chat.Address,
			LocalID:    localID,
			Err:        "connection refused",
		})
		if !handled {
			t.Fatal("MessageSendResolvedMsg was not handled")
		}
		if cmd == nil {
			t.Fatal("expected a notification cmd for the failed queued send")
		}
		m = next

		got := m.currentMessages()[0]
		if got.Pending {
			t.Error("Pending = true after resolution, want false")
		}
		if !got.Failed {
			t.Error("Failed = false, want true")
		}
	})
}

// TestSendCurrentInputMarksRealFailure guards against a genuine send error
// (not queued) being silently dropped or shown as delivered - the typed
// text must still appear (nothing lost) but flagged Failed, and the error
// must be surfaced via a notification.
func TestSendCurrentInputMarksRealFailure(t *testing.T) {
	m := newTestModelWithSender(&fakeErrSender{err: errTestSend}, nil)
	chat := Chat{Address: "bob@example.test"}
	m.accounts = []Account{{Chats: []Chat{chat}, Messages: map[int][]Message{}}}
	if cmd := m.chats.SetItems([]rowlist.Item{chat}); cmd != nil {
		_ = cmd()
	}
	m.chats.Select(0)
	m.input.SetValue("hello")

	m, _, cmd := settleSends(t, m, m.sendCurrentInput())

	msgs := m.currentMessages()
	if len(msgs) != 1 {
		t.Fatalf("currentMessages() has %d entries, want 1", len(msgs))
	}
	got := msgs[0]
	if !got.Failed {
		t.Error("Failed = false, want true for a real send error")
	}
	if got.Pending {
		t.Error("Pending = true, want false for a real (non-queued) failure")
	}
	if got.Content != "hello" {
		t.Errorf("Content = %q, want the typed text preserved", got.Content)
	}
	if cmd == nil {
		t.Fatal("sendCurrentInput() returned a nil cmd, want a notification surfacing the error")
	}
}

// TestSendCurrentInputMarksLocalEchoEncrypted guards against the local
// optimistic echo of a just-sent message silently reporting itself as
// plaintext regardless of the chat's actual encryption mode - adapter.go's
// Send only succeeds without falling back to plaintext, so a successful send
// under a configured encryption mode means the message really did go out
// encrypted, but this in-memory copy has no other way to know that before
// the next reload from storage.
func TestSendCurrentInputMarksLocalEchoEncrypted(t *testing.T) {
	tests := []struct {
		mode          string
		wantEncrypted bool
		wantMethod    string
	}{
		{mode: "omemo-v1", wantEncrypted: true, wantMethod: "omemo-v1"},
		{mode: "omemo-v2", wantEncrypted: true, wantMethod: "omemo-v2"},
		{mode: "gpg", wantEncrypted: true, wantMethod: "gpg"},
		{mode: "none", wantEncrypted: false, wantMethod: ""},
	}

	for _, tt := range tests {
		t.Run(tt.mode, func(t *testing.T) {
			sender := &fakeSuccessSender{}
			m := newTestModelWithSender(sender, nil)
			chat := Chat{Address: "bob@example.test", EncryptionMode: tt.mode}
			m.accounts = []Account{{Chats: []Chat{chat}, Messages: map[int][]Message{}}}
			if cmd := m.chats.SetItems([]rowlist.Item{chat}); cmd != nil {
				_ = cmd()
			}
			m.chats.Select(0)
			m.input.SetValue("hello")

			m, _, _ = settleSends(t, m, m.sendCurrentInput())

			msgs := m.currentMessages()
			if len(msgs) != 1 {
				t.Fatalf("currentMessages() has %d entries, want 1", len(msgs))
			}
			got := msgs[0]
			if got.Encrypted != tt.wantEncrypted {
				t.Errorf("Encrypted = %v, want %v", got.Encrypted, tt.wantEncrypted)
			}
			if got.EncMethod != tt.wantMethod {
				t.Errorf("EncMethod = %q, want %q", got.EncMethod, tt.wantMethod)
			}
		})
	}
}

// fakeHistorySearcher is a stub Daemon for testing search-in-chat
// without any real storage/decrypt dependency: SearchHistory just returns
// whatever matches were configured for the query it's asked about.
type fakeHistorySearcher struct {
	stubDaemon
	matches []Message
}

func (f *fakeHistorySearcher) SearchHistory(accountIdx int, to, query string) Cmd {
	return func() Msg {
		return HistorySearchResultMsg{AccountIdx: accountIdx, From: to, Query: query, Messages: f.matches}
	}
}

// searchAndLoad is a fake daemon that searches with one fake and loads
// history windows with another.
type searchAndLoad struct {
	*fakeHistoryLoader
	searcher *fakeHistorySearcher
}

func (s searchAndLoad) SearchHistory(accountIdx int, to, query string) Cmd {
	return s.searcher.SearchHistory(accountIdx, to, query)
}

// newTestModelWithMessages builds a model with a single open chat containing
// msgs (as the chat's currently-loaded window) and searcher wired up as its
// Daemon, for tests exercising search-in-chat.
func newTestModelWithMessages(msgs []Message, searcher Daemon) Model {
	m := newTestModelWithSender(nil, nil)
	m.daemon = searcher
	chat := Chat{Address: "bob@example.test"}
	m.accounts = []Account{{Chats: []Chat{chat}, Messages: map[int][]Message{0: msgs}}}
	if cmd := m.chats.SetItems([]rowlist.Item{chat}); cmd != nil {
		_ = cmd()
	}
	m.chats.Select(0)
	m.selectedView = viewChat
	m.refreshViewport()
	return m
}

// TestSearchChatOpensPromptRunsSearchAndJumpsToResult guards the full
// search-in-chat flow: Ctrl+/ opens the query prompt, enter submits it and
// runs Daemon.SearchHistory (whose result — the chat's entire
// history, since a real implementation scans everything, plus which indices
// matched — arrives as HistorySearchResultMsg), the results popup opens
// showing those matches, and picking one loads it as the chat's in-memory
// window with the selection on the matched message.
func TestSearchChatOpensPromptRunsSearchAndJumpsToResult(t *testing.T) {
	fullHistory := []Message{
		{ID: "msg0", StoreID: 1, Content: "hello there"},
		{ID: "msg1", StoreID: 2, Content: "nothing to see"},
		{ID: "msg2", StoreID: 3, Content: "hello again"},
	}
	searcher := &fakeHistorySearcher{matches: []Message{fullHistory[0], fullHistory[2]}}
	m := newTestModelWithMessages(fullHistory[:1], searcher)
	loader := &fakeHistoryLoader{
		fakeSuccessSender: &fakeSuccessSender{},
		response:          HistoryWindowMsg{Messages: fullHistory},
	}
	m.daemon = searchAndLoad{loader, searcher}

	next, _ := m.Update(evKey("ctrl+/"))
	m = next.(Model)
	if modalTitle(m) != "Search" {
		t.Fatalf("Ctrl+/ opened %q, want the search", modalTitle(m))
	}

	for _, r := range "hello" {
		next, _ := m.Update(keyText(string(r)))
		m = next.(Model)
	}

	next, cmd := m.Update(keyText("enter"))
	m = next.(Model)
	if modalTitle(m) != "Search: hello" {
		t.Fatalf("submitting showed %q, want the results", modalTitle(m))
	}
	if resultsOf(m) == nil || resultsOf(m).status == "" {
		t.Fatal("results not opened in their busy state after submitting")
	}
	resultMsg := nonIdleCmd(cmd)
	if resultMsg == nil {
		t.Fatal("submitting the query returned no cmd to run the search")
	}

	next, _ = m.Update(resultMsg)
	m = next.(Model)
	if resultsOf(m) == nil || resultsOf(m).status != "" {
		t.Fatal("results still busy after HistorySearchResultMsg arrived")
	}
	if len(resultsOf(m).matches) != 2 {
		t.Fatalf("matches = %v, want 2", resultsOf(m).matches)
	}

	next, pickCmd := m.Update(keyText("enter"))
	m = next.(Model)
	if resultsOf(m) != nil {
		t.Fatal("results still open after picking a result")
	}
	windowMsg := nonIdleCmd(pickCmd)
	if windowMsg == nil {
		t.Fatal("picking a result returned no cmd to load its window")
	}
	next, _ = m.Update(windowMsg)
	m = next.(Model)
	if m.selectedMsg != 2 {
		t.Fatalf("selectedMsg after picking the newest result = %d, want 2", m.selectedMsg)
	}
	if got := m.accounts[0].Messages[0]; len(got) != len(fullHistory) {
		t.Fatalf("chat's loaded window has %d messages, want %d (the full history)", len(got), len(fullHistory))
	}
}

// fakePurgeSender records every PurgeMessage call, for verifying the second
// delete on an already-retracted message really goes through the daemon
// instead of only vanishing from the local view.
type fakePurgeSender struct {
	stubDaemon
	lastAccountIdx int
	lastTo, lastID string
	calls          int
	err            error
}

func (f *fakePurgeSender) Send(int, string, string, SendOptions) (string, error) {
	return "msg-id", nil
}
func (f *fakePurgeSender) SetTyping(int, string, Typing) error     { return nil }
func (f *fakePurgeSender) MarkRetracted(int, string, string) error { return nil }
func (f *fakePurgeSender) DeleteQueued(int, string) error          { return nil }
func (f *fakePurgeSender) PurgeMessage(accountIdx int, to, id string) error {
	f.calls++
	f.lastAccountIdx, f.lastTo, f.lastID = accountIdx, to, id
	return f.err
}

// TestDeleteRetractedMessagePurgesIt checks the second step of the two-step
// delete: a message already flagged Retracted (the first delete only hides
// it, keeping the original) asks for the irreversible purge instead, and
// confirming it erases the message locally - sender.PurgeMessage plus removal
// from the chat, with the chat-list preview falling back to the message
// before it.
func TestDeleteRetractedMessagePurgesIt(t *testing.T) {
	sender := &fakePurgeSender{}
	m := newTestModelWithSender(sender, nil)
	m.selectedView = viewChat
	chat := Chat{Address: "bob@example.test", LastMessage: retractedPreview}
	msgs := []Message{
		{Author: "Bob", Content: "hi", ID: "m1"},
		{Author: "me", Content: "oops", IsMe: true, ID: "m2", Retracted: true},
	}
	m.accounts = []Account{{Chats: []Chat{chat}, Messages: map[int][]Message{0: msgs}}}
	if cmd := m.chats.SetItems([]rowlist.Item{chat}); cmd != nil {
		_ = cmd()
	}
	m.selectedMsg = 1

	// Deleting an already-deleted message must ask about the purge, not
	// silently repeat the retraction.
	if cmd := m.actionDeleteMessage(); cmd != nil {
		_ = cmd()
	}
	if modalTitle(m) != "Erase this message for good?" {
		t.Fatalf("delete opened %q, want the purge confirmation", modalTitle(m))
	}

	next, cmd := m.Update(keyCode('y'))
	m = next.(Model)
	_ = nonIdleCmd(cmd)

	if sender.calls != 1 {
		t.Fatalf("PurgeMessage calls = %d, want 1", sender.calls)
	}
	if sender.lastTo != "bob@example.test" || sender.lastID != "m2" {
		t.Errorf("PurgeMessage(to=%q, id=%q), want (bob@example.test, m2)", sender.lastTo, sender.lastID)
	}

	got := m.currentMessages()
	if len(got) != 1 || got[0].ID != "m1" {
		t.Fatalf("currentMessages() = %+v, want only m1 left", got)
	}
	if m.selectedMsg != 0 {
		t.Errorf("selectedMsg = %d, want 0 (clamped to the new last message)", m.selectedMsg)
	}
	if m.modals.Open() {
		t.Error("the confirmation stayed open after y")
	}
	if last, ok := m.accounts[0].Chats[0], true; !ok || last.LastMessage != "hi" {
		t.Errorf("chat LastMessage = %q, want %q (the purged message is gone, not shown as deleted)", last.LastMessage, "hi")
	}
}

// TestDeleteNotRetractedMessageAsksForRetraction is the counterpart: a
// message that hasn't been deleted yet must still get the retract-only
// confirmation, so a first delete can never erase anything.
func TestDeleteNotRetractedMessageAsksForRetraction(t *testing.T) {
	sender := &fakePurgeSender{}
	m := newTestModelWithSender(sender, nil)
	m.selectedView = viewChat
	chat := Chat{Address: "bob@example.test"}
	msgs := []Message{{Author: "me", Content: "hello", IsMe: true, ID: "m1"}}
	m.accounts = []Account{{Chats: []Chat{chat}, Messages: map[int][]Message{0: msgs}}}
	if cmd := m.chats.SetItems([]rowlist.Item{chat}); cmd != nil {
		_ = cmd()
	}
	m.selectedMsg = 0

	if cmd := m.actionDeleteMessage(); cmd != nil {
		_ = cmd()
	}
	if modalTitle(m) != "Delete message?" {
		t.Fatalf("delete opened %q, want the retract-only confirmation", modalTitle(m))
	}

	next, _ := m.Update(keyCode('y'))
	m = next.(Model)

	if sender.calls != 0 {
		t.Errorf("PurgeMessage calls = %d, want 0 - a first delete never erases content", sender.calls)
	}
	got := m.currentMessages()
	if len(got) != 1 || !got[0].Retracted {
		t.Fatalf("currentMessages() = %+v, want the message kept and flagged retracted", got)
	}
}

// TestMessagePurgedMsgRemovesMessage covers the push side: another TUI
// attached to the same daemon purged a message, so this one must drop it too
// rather than keep showing a row whose storage is gone.
func TestMessagePurgedMsgRemovesMessage(t *testing.T) {
	m := newTestModelWithSender(&fakeSuccessSender{}, nil)
	m.selectedView = viewChat
	chat := Chat{Address: "bob@example.test"}
	msgs := []Message{
		{Author: "Bob", Content: "hi", ID: "m1"},
		{Author: "Bob", Content: "gone", ID: "m2", Retracted: true},
	}
	m.accounts = []Account{{Chats: []Chat{chat}, Messages: map[int][]Message{0: msgs}}}
	if cmd := m.chats.SetItems([]rowlist.Item{chat}); cmd != nil {
		_ = cmd()
	}
	m.selectedMsg = 1

	updated, _ := m.Update(MessagePurgedMsg{AccountIdx: 0, Peer: "bob@example.test", MessageID: "m2"})
	m = updated.(Model)

	got := m.currentMessages()
	if len(got) != 1 || got[0].ID != "m1" {
		t.Fatalf("currentMessages() = %+v, want only m1 left", got)
	}
	if m.selectedMsg != 0 {
		t.Errorf("selectedMsg = %d, want 0", m.selectedMsg)
	}
}

// TestPurgePromptShowsOriginalPreview checks the purge confirmation names the
// message by its hidden original content (MessagePreviewContent would say
// "message deleted", which identifies nothing), truncated like every other
// preview rather than spilling a long body into the popup.
func TestPurgePromptShowsOriginalPreview(t *testing.T) {
	m := newTestModelWithSender(&fakeSuccessSender{}, nil)
	m.selectedView = viewChat
	long := strings.Repeat("secret ", 30)
	chat := Chat{Address: "bob@example.test"}
	msgs := []Message{{Author: "Bob", Content: long, ID: "m1", Retracted: true}}
	m.accounts = []Account{{Chats: []Chat{chat}, Messages: map[int][]Message{0: msgs}}}
	if cmd := m.chats.SetItems([]rowlist.Item{chat}); cmd != nil {
		_ = cmd()
	}
	m.selectedMsg = 0
	m.actionDeleteMessage()

	got := m.modals.Top().Body.View()

	if strings.Contains(got, retractedPreview) {
		t.Errorf("purge prompt says %q instead of naming the message:\n%s", retractedPreview, got)
	}
	if !strings.Contains(got, "Bob: secret") {
		t.Errorf("purge prompt doesn't preview the original content:\n%s", got)
	}
	for _, line := range strings.Split(got, "\n") {
		if len(line) > 200 { // styled, so not a strict width check - just no untruncated body
			t.Errorf("prompt line is %d chars, want the preview truncated: %q", len(line), line)
		}
	}
	if !strings.Contains(got, "…") {
		t.Errorf("long content wasn't truncated with an ellipsis:\n%s", got)
	}
}
