package ui

import (
	"slices"
	"testing"
)

// drops are the ways the message b, one of ours, leaves the chat it's loaded
// in without being picked: found by the ID or the LocalID it's given.
var drops = map[string]struct {
	b    Message
	drop Msg
}{
	"erased elsewhere":         {Message{ID: "b"}, MessagePurgedMsg{Peer: previewed, MessageID: "b"}},
	"unsent, deleted":          {Message{LocalID: "lb", Pending: true}, OutboxDeletedMsg{To: previewed, LocalID: "lb"}},
	"its stored copy is there": {Message{LocalID: "lb"}, textSentMsg{to: previewed, localID: "lb", id: "d"}},
}

func contents(msgs []Message) string {
	var s string
	for _, msg := range msgs {
		s += msg.Content
	}
	return s
}

// dropModel is bob's chat open on a, b, c and d.
func dropModel(b Message) Model {
	b.IsMe, b.Content = true, "b"
	return newTestModelWithMessages([]Message{{ID: "a", Content: "a"}, b, {ID: "c", Content: "c"}, {ID: "d", Content: "d"}}, &fakeSuccessSender{})
}

// TestDroppedMessageKeepsMarks: with a message gone, the selection, the flash
// and the click a second one would make a double stay on theirs.
func TestDroppedMessageKeepsMarks(t *testing.T) {
	for name, way := range drops {
		for marked, want := range []struct{ selected, other int }{{0, 0}, {1, -1}, {1, 1}, {2, 2}} {
			t.Run(name+", marked "+string("abcd"[marked]), func(t *testing.T) {
				m := dropModel(way.b)
				m.selectedMsg, m.flashMsgIdx, m.lastClickedMsgIdx = marked, marked, marked
				m = run(t, m, way.drop)
				if got := contents(m.currentMessages()); got != "acd" {
					t.Fatalf("left %q, want acd", got)
				}
				if m.selectedMsg != want.selected || m.flashMsgIdx != want.other || m.lastClickedMsgIdx != want.other {
					t.Errorf("selected %d, flashed %d, clicked %d; want %d, %d, %d", m.selectedMsg, m.flashMsgIdx, m.lastClickedMsgIdx, want.selected, want.other, want.other)
				}
			})
		}
	}
}

// TestDroppedFromAnotherChat: a message gone from a chat not on screen
// leaves the marks in the one that is.
func TestDroppedFromAnotherChat(t *testing.T) {
	for name, way := range drops {
		t.Run(name, func(t *testing.T) {
			m := dropModel(way.b)
			m.accounts[0].Chats = append(m.accounts[0].Chats, Chat{Address: "carol@example.test"})
			m.accounts[0].Messages[1] = slices.Repeat([]Message{{Content: "x"}}, 4)
			m.chats.SetItems(chatItems(m.accounts[0].Chats))
			m.chats.SelectItem(1)
			m.selectedMsg, m.flashMsgIdx, m.lastClickedMsgIdx = 3, 3, 3
			m = run(t, m, way.drop)
			if got := contents(m.accounts[0].Messages[m.chatIndexByAddress(0, previewed)]); got != "acd" {
				t.Fatalf("left %q, want acd", got)
			}
			if m.selectedAddress() != "carol@example.test" || m.selectedMsg != 3 || m.flashMsgIdx != 3 || m.lastClickedMsgIdx != 3 {
				t.Errorf("in %s: selected %d, flashed %d, clicked %d; want all 3", m.selectedAddress(), m.selectedMsg, m.flashMsgIdx, m.lastClickedMsgIdx)
			}
		})
	}
}

// TestDroppedLastAndOnly: without the last message the one before it is
// selected, and none is with none left.
func TestDroppedLastAndOnly(t *testing.T) {
	m := newTestModelWithMessages([]Message{{ID: "a", Content: "a"}, {ID: "b", Content: "b"}}, nil)
	m.selectedMsg = 1
	for i, id := range []string{"b", "a"} {
		m = run(t, m, MessagePurgedMsg{Peer: previewed, MessageID: id})
		if want := -i; m.selectedMsg != want {
			t.Errorf("without %s: selected %d, want %d", id, m.selectedMsg, want)
		}
	}
	m = run(t, m, MessagePurgedMsg{Peer: previewed, MessageID: "a"}) // gone already
	if len(m.currentMessages()) != 0 {
		t.Error("a message is back")
	}
}

// TestTrimmedMessagesKeepMarks: marks stay on their messages, or go with
// them, when the oldest are unloaded to make room.
func TestTrimmedMessagesKeepMarks(t *testing.T) {
	for marked, want := range []int{-1, 0, 1, 2} {
		m := dropModel(Message{ID: "b"})
		m.maxMessagesPerChat = 4
		m.flashMsgIdx, m.lastClickedMsgIdx = marked, marked
		m = run(t, m, IncomingMessageMsg{From: previewed, Message: Message{ID: "e", Content: "e"}})
		if got := contents(m.currentMessages()); got != "bcde" {
			t.Fatalf("loaded %q, want bcde", got)
		}
		if m.flashMsgIdx != want || m.lastClickedMsgIdx != want {
			t.Errorf("marked %d: flashed %d, clicked %d; want %d", marked, m.flashMsgIdx, m.lastClickedMsgIdx, want)
		}
	}
}
