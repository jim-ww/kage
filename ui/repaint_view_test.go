package ui

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

// changes are what happens to messages of a longChatModel's chat without
// the user scrolling, each to the message with the ID given.
var changes = map[string]func(id string) Msg{
	"corrected to more": func(id string) Msg {
		return MessageCorrectedMsg{From: "bob@example.test", ReplaceID: id, NewContent: strings.Repeat("longer ", 400)}
	},
	"corrected to less": func(id string) Msg {
		return MessageCorrectedMsg{From: "bob@example.test", ReplaceID: id, NewContent: "short"}
	},
	"reacted to": func(id string) Msg {
		return MessageReactionsMsg{From: "bob@example.test", MessageID: id, Reactions: []Reaction{{Emoji: "👍", Count: 1}}}
	},
	"retracted": func(id string) Msg { return MessageRetractedMsg{From: "bob@example.test", RetractID: id} },
	"purged":    func(id string) Msg { return MessagePurgedMsg{Peer: "bob@example.test", MessageID: id} },
	"decrypted": func(id string) Msg {
		i, _ := strconv.Atoi(id[1:])
		return MessageDecryptedMsg{From: "bob@example.test", StoreID: int64(i + 1), Content: strings.Repeat("secret ", 400)}
	},
}

// TestChangedMessageKeepsFollowing: whatever happens to the last message, a
// chat at the bottom stays there, and shows the next message.
func TestChangedMessageKeepsFollowing(t *testing.T) {
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			m := longChatModel(t)
			m = run(t, m, change("m59"))
			if !m.viewport.AtBottom() {
				t.Error("the chat isn't at the bottom")
			}
			m = run(t, m, IncomingMessageMsg{From: "bob@example.test", Message: Message{ID: "new", Content: "NEWEST", Author: "bob", SentAt: time.Unix(5000, 0)}})
			if !strings.Contains(m.viewport.View(), "NEWEST") {
				t.Error("the next message isn't shown")
			}
		})
	}
}

// TestChangedMessageKeepsPlace: whatever happens to a message above, a chat
// scrolled up shows what it did.
func TestChangedMessageKeepsPlace(t *testing.T) {
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			m := longChatModel(t)
			m.viewport.SetYOffset(m.msgOffsets[20] + 2)
			before := plainText(m.viewport.View())
			m = run(t, m, change("m5"))
			if after := plainText(m.viewport.View()); after != before {
				t.Errorf("the chat moved:\nbefore:\n%s\nafter:\n%s", before, after)
			}
		})
	}
}

// TestTopMessageGone: the message at the top of the view erased, the one
// after it is there.
func TestTopMessageGone(t *testing.T) {
	m := longChatModel(t)
	m.viewport.SetYOffset(m.msgOffsets[20] + 2)
	m = run(t, m, changes["purged"]("m20"))
	if got := m.accounts[0].Messages[0][topMessage(m)].ID; got != "m21" {
		t.Errorf("%s is at the top, want m21", got)
	}
}
