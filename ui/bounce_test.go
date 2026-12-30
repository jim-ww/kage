package ui

import (
	"strings"
	"testing"
)

// TestBounceOverridesAck checks a message the recipient's side bounced is
// shown failed even though our server had acked it, with a notice saying
// why - while a plain dropped-connection failure still defers to the ack.
func TestBounceOverridesAck(t *testing.T) {
	m := newTestModelWithMessages([]Message{{ID: "m1", IsMe: true, Content: "hi", ServerAcked: true}}, nil)

	next, _ := m.Update(MessageSendFailedMsg{To: "bob@example.test", MessageID: "m1"})
	m = next.(Model)
	if m.currentMessages()[0].Failed {
		t.Fatal("a dropped-connection failure overrode the ack")
	}

	next, _ = m.Update(MessageSendFailedMsg{To: "bob@example.test", MessageID: "m1", Reason: "service unavailable"})
	m = next.(Model)
	got := m.currentMessages()[0]
	if !got.Failed || got.ServerAcked {
		t.Fatalf("after bounce: failed=%v acked=%v", got.Failed, got.ServerAcked)
	}
	if !strings.Contains(m.noticeText, "not delivered to bob@example.test: service unavailable") {
		t.Fatalf("notice %q", m.noticeText)
	}
}

// TestDroppedConnectionYieldsToArrival: a message lost with the connection
// is shown failed only until word that it arrived, whichever comes first.
func TestDroppedConnectionYieldsToArrival(t *testing.T) {
	const bob = "bob@example.test"
	dropped := MessageSendFailedMsg{To: bob, MessageID: "m1"}
	for name, tc := range map[string]struct {
		msgs   []Msg
		failed bool
	}{
		"dropped":                {[]Msg{dropped}, true},
		"dropped, then receipt":  {[]Msg{dropped, MessageDeliveredMsg{From: bob, MessageID: "m1"}}, false},
		"receipt, then dropped":  {[]Msg{MessageDeliveredMsg{From: bob, MessageID: "m1"}, dropped}, false},
		"dropped, then acked":    {[]Msg{dropped, MessageServerAckedMsg{To: bob, MessageID: "m1"}}, false},
		"acked, then dropped":    {[]Msg{MessageServerAckedMsg{To: bob, MessageID: "m1"}, dropped}, false},
		"another one is dropped": {[]Msg{MessageSendFailedMsg{To: bob, MessageID: "m2"}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			m := newTestModelWithMessages([]Message{{ID: "m1", IsMe: true, Content: "hi"}}, nil)
			m = run(t, m, WindowSizeMsg{Width: 120, Height: 40})
			for _, msg := range tc.msgs {
				m = run(t, m, msg)
			}
			if got := m.currentMessages()[0]; got.Failed != tc.failed {
				t.Errorf("failed: %v, want %v", got.Failed, tc.failed)
			}
			if shown := strings.Contains(plainText(m.viewport.View()), "✗"); shown != tc.failed {
				t.Errorf("shown failed: %v, want %v", shown, tc.failed)
			}
			if m.noticeText != "" {
				t.Errorf("notice %q, though the chat is open", m.noticeText)
			}
		})
	}
}

// TestDroppedConnectionInAnotherChat: a message lost in a chat not on screen
// is told of in a notice, unless it did arrive.
func TestDroppedConnectionInAnotherChat(t *testing.T) {
	for name, tc := range map[string]struct {
		acked  bool
		notice string
	}{
		"lost":    {false, "send failed: connection dropped"},
		"arrived": {true, ""},
	} {
		t.Run(name, func(t *testing.T) {
			m := newTestModelWithMessages([]Message{{ID: "m1", Content: "hi"}}, nil)
			m.accounts[0].Chats = append(m.accounts[0].Chats, Chat{Address: "carol@example.test"})
			other := len(m.accounts[0].Chats) - 1
			m.accounts[0].Messages[other] = []Message{{ID: "c1", IsMe: true, Content: "hey", ServerAcked: tc.acked}}
			m = run(t, m, MessageSendFailedMsg{To: "carol@example.test", MessageID: "c1"})
			if m.noticeText != tc.notice {
				t.Errorf("notice %q, want %q", m.noticeText, tc.notice)
			}
		})
	}
}
