package ui

import (
	"errors"
	"testing"
)

const previewed = "bob@example.test"

// previewWorld is bob's chat open on a, still unsent, b and c, its preview
// c's; change alters c.
func previewWorld(change func(c *Message)) func() goldenWorld {
	msgs := []Message{
		{StoreID: 1, LocalID: "la", Pending: true, Author: "me", IsMe: true, Content: "a", SentAt: ts(14, 9, 0)},
		{ID: "b", StoreID: 2, LocalID: "lb", Author: "me", IsMe: true, Content: "b", SentAt: ts(14, 9, 1)},
		{ID: "c", StoreID: 3, LocalID: "lc", Author: "me", IsMe: true, Content: "c", SentAt: ts(14, 9, 2)},
	}
	if change != nil {
		change(&msgs[2])
	}
	return with(chatWorld, bobMsgs(msgs...), bobChat(func(c *Chat) {
		c.LastMessage, c.LastActivity = NewestPreview(msgs[2]), ts(14, 9, 2)
	}))
}

func previewedChat(t *testing.T, m Model) Chat {
	t.Helper()
	chat, ok := chatNamed(m, previewed)
	if !ok {
		t.Fatal("bob isn't listed")
	}
	return chat
}

// TestPreviewIsTheNewest: whatever comes of a chat's messages, the list
// previews the newest of them.
func TestPreviewIsTheNewest(t *testing.T) {
	unsent := func(c *Message) { c.ID, c.Pending = "", true }
	failed := func(c *Message) { c.ID, c.Failed = "", true }
	purged := func(c *Message) { c.Retracted = true }
	reacted := func(c *Message) { c.Reactions = []Reaction{{Emoji: "👍", Count: 1}} }
	send := func(msgs ...Msg) func(d *driver) {
		return func(d *driver) {
			for _, msg := range msgs {
				d.send(msg)
			}
		}
	}
	later := IncomingMessageMsg{From: previewed, Message: Message{ID: "d", Content: "d", SentAt: ts(14, 9, 5)}}
	for name, tc := range map[string]struct {
		newest func(c *Message)
		do     func(d *driver)
		want   string
	}{
		"unsent one deleted":               {unsent, func(d *driver) { d.keys("ctrl+shift+d y") }, "b"},
		"failed one deleted":               {failed, func(d *driver) { d.keys("ctrl+shift+d y") }, "b"},
		"unsent one deleted elsewhere":     {unsent, send(OutboxDeletedMsg{To: previewed, LocalID: "lc"}), "b"},
		"unsent one deleted, not the last": {nil, send(OutboxDeletedMsg{To: previewed, LocalID: "lb"}), "c"},
		"erased":                           {purged, func(d *driver) { d.keys("ctrl+shift+d y") }, "b"},
		"erased elsewhere":                 {purged, send(MessagePurgedMsg{Peer: previewed, MessageID: "c"}), "b"},
		"an older one sent at last":        {nil, send(MessageSendResolvedMsg{To: previewed, LocalID: "la", ID: "a"}), "c"},
		"an older one failed at last":      {nil, send(MessageSendResolvedMsg{To: previewed, LocalID: "la", Err: "refused"}), "c"},
		"the last one sent at last":        {unsent, send(MessageSendResolvedMsg{To: previewed, LocalID: "lc", ID: "c", Attachments: []string{"https://x.test/f.png"}, Content: "https://x.test/f.png"}), "f.png"},
		"an older file queued again":       {nil, send(ComposedSendResultMsg{To: previewed, Queued: true, QueuedLocalID: "la", QueuedPath: "/tmp/q.png"}), "c"},
		"a new file queued":                {nil, send(ComposedSendResultMsg{To: previewed, Queued: true, QueuedLocalID: "new", QueuedPath: "/tmp/q.png"}), "[queued: q.png]"},
		"file sent and answered": {nil, send(
			IncomingMessageMsg{From: previewed, Message: Message{ID: "f", IsMe: true, Content: "https://x.test/f.png", Attachments: []string{"https://x.test/f.png"}, SentAt: ts(14, 9, 4)}},
			later, FileSendResultMsg{To: previewed, Path: "/tmp/f.png", URL: "https://x.test/f.png", ID: "f"}), "d"},
		"files sent and answered": {nil, send(
			IncomingMessageMsg{From: previewed, Message: Message{ID: "f", IsMe: true, Content: "https://x.test/f.png", Attachments: []string{"https://x.test/f.png"}, SentAt: ts(14, 9, 4)}},
			later, ComposedSendResultMsg{To: previewed, Messages: []SentMessage{{ID: "f", Content: "https://x.test/f.png", Attachments: []string{"https://x.test/f.png"}}}}), "d"},
		"second file failed": {nil, send(ComposedSendResultMsg{To: previewed, Err: errors.New("refused"),
			Messages:      []SentMessage{{ID: "f", Content: "https://x.test/f.png", Attachments: []string{"https://x.test/f.png"}}},
			FailedLocalID: "lf", FailedPaths: []string{"/tmp/g.png"}}), "[failed: g.png]"},
		"an older one sent, the last reacted to": {func(c *Message) { c.Reactions = []Reaction{{Emoji: "👍", Count: 1}} },
			send(MessageSendResolvedMsg{To: previewed, LocalID: "la", ID: "a"}), "reacted 👍"},
		"edited elsewhere, reacted to": {reacted, send(MessageCorrectedMsg{From: previewed, ReplaceID: "c", NewContent: "z"}), "reacted 👍"},
		"edited, reacted to":           {reacted, func(d *driver) { d.keys("ctrl+e z enter") }, "reacted 👍"},
		"edited elsewhere":             {nil, send(MessageCorrectedMsg{From: previewed, ReplaceID: "c", NewContent: "z"}), "z"},
		"edited":                       {nil, func(d *driver) { d.keys("ctrl+e z enter") }, "cz"},
		"reaction taken back":          {reacted, send(MessageReactionsMsg{From: previewed, MessageID: "c"}), "c"},
		"retracted, reacted to":        {reacted, send(MessageRetractedMsg{From: previewed, RetractID: "c"}), retractedPreview},
		"delivered":                    {nil, send(MessageDeliveredMsg{From: previewed, MessageID: "c"}), "c"},
		"stored as older than another": {nil, send(IncomingMessageMsg{From: previewed, Message: Message{ID: "c", StoreID: 3, IsMe: true, Content: "c", SentAt: ts(14, 8, 0)}}), "b"},
	} {
		t.Run(name, func(t *testing.T) {
			fixClock(t)
			d := previewWorld(tc.newest)().start(t, 120, 40)
			tc.do(d)
			if got := previewedChat(t, d.m).LastMessage; got != tc.want {
				t.Errorf("the preview is %q, want %q", got, tc.want)
			}
		})
	}
}

// TestAddedChatPreviewsReaction: a chat added with its newest message
// reacted to previews that, as it would had the reaction come later.
func TestAddedChatPreviewsReaction(t *testing.T) {
	fixClock(t)
	d := previewWorld(nil)().start(t, 120, 40)
	d.send(ChatAddedMsg{Chat: Chat{Name: "Zed", Address: "zed@example.test"}, Messages: []Message{
		{ID: "z", StoreID: 9, Author: "Zed", Content: "z", SentAt: ts(14, 9, 3), Reactions: []Reaction{{Emoji: "👍", Count: 1}}},
	}})
	chat, ok := chatNamed(d.m, "zed@example.test")
	if !ok || chat.LastMessage != "reacted 👍" {
		t.Errorf("added: %v, the preview is %q; want reacted 👍", ok, chat.LastMessage)
	}
}

// TestDeletingKeepsChatInPlace: deleting a chat's newest message doesn't
// make the chat the most recent.
func TestDeletingKeepsChatInPlace(t *testing.T) {
	for name, change := range map[string]func(c *Message){
		"unsent": func(c *Message) { c.ID, c.Pending = "", true },
		"erased": func(c *Message) { c.Retracted = true },
	} {
		t.Run(name, func(t *testing.T) {
			fixClock(t)
			d := previewWorld(change)().start(t, 120, 40)
			d.keys("ctrl+shift+d y")
			if n := len(d.m.currentMessages()); n != 2 {
				t.Fatalf("%d messages are left, want 2", n)
			}
			if got := previewedChat(t, d.m).LastActivity; !got.Equal(ts(14, 9, 2)) {
				t.Errorf("last active %v, want as before", got)
			}
		})
	}
}

// TestPreviewOfEmptiedChat: with its only message deleted, a chat previews
// none.
func TestPreviewOfEmptiedChat(t *testing.T) {
	fixClock(t)
	d := with(previewWorld(nil), bobMsgs(Message{LocalID: "lc", Author: "me", IsMe: true, Pending: true, Content: "c", SentAt: ts(14, 9, 2)}))().start(t, 120, 40)
	d.keys("ctrl+shift+d y")
	if got := previewedChat(t, d.m).LastMessage; got != "" {
		t.Errorf("the preview is %q, want none", got)
	}
}

// TestPreviewMidHistory: with only older messages loaded, a change to the
// last of them isn't previewed, and what became of the newest is once the
// newest are loaded.
func TestPreviewMidHistory(t *testing.T) {
	older := []Message{{ID: "x", StoreID: 1, Author: "Bob", Content: "x", SentAt: ts(13, 9, 0)}, {ID: "y", StoreID: 2, Author: "Bob", Content: "y", SentAt: ts(13, 9, 1)}}
	for name, msg := range map[string]Msg{
		"edited":    MessageCorrectedMsg{From: previewed, ReplaceID: "y", NewContent: "z"},
		"retracted": MessageRetractedMsg{From: previewed, RetractID: "y"},
		"reacted":   MessageReactionsMsg{From: previewed, MessageID: "y", Reactions: []Reaction{{Emoji: "👍", Count: 1}}},
		"decrypted": MessageDecryptedMsg{From: previewed, StoreID: 2, Content: "z"},
		"file":      FileTransferUpdatedMsg{Chat: previewed, ID: "y", File: FileTransferInfo{Name: "f"}},
		"erased":    MessagePurgedMsg{Peer: previewed, MessageID: "y"},
	} {
		t.Run(name, func(t *testing.T) {
			fixClock(t)
			d := previewWorld(nil)().start(t, 120, 40)
			d.send(HistoryWindowMsg{From: previewed, Messages: append([]Message(nil), older...), HasNewer: true})
			d.send(msg)
			if got := previewedChat(t, d.m).LastMessage; got != "c" {
				t.Errorf("the preview is %q, want the newest's, c", got)
			}
			d.send(HistoryWindowMsg{From: previewed, HasOlder: true, Messages: []Message{{ID: "c", StoreID: 3, Author: "me", IsMe: true, Content: "c, edited", SentAt: ts(14, 9, 2)}}})
			if got := previewedChat(t, d.m).LastMessage; got != "c, edited" {
				t.Errorf("with the newest loaded the preview is %q", got)
			}
		})
	}
}

// TestPreviewOfOneNotLoaded: a message that comes while only older ones are
// loaded is previewed if it's the chat's newest, live or from the archive.
func TestPreviewOfOneNotLoaded(t *testing.T) {
	for _, tc := range []struct {
		msg  Message
		want string
	}{
		{Message{ID: "d", Author: "Bob", Content: "d", SentAt: ts(14, 9, 5)}, "d"},
		{Message{ID: "d", Author: "Bob", Content: "delayed", SentAt: ts(13, 12, 0)}, "c"},
	} {
		for name, msg := range map[string]Msg{
			"live":    IncomingMessageMsg{From: previewed, Message: tc.msg},
			"archive": HistorySyncedMsg{From: previewed, Messages: []Message{tc.msg}},
		} {
			t.Run(tc.msg.Content+" "+name, func(t *testing.T) {
				fixClock(t)
				d := previewWorld(nil)().start(t, 120, 40)
				d.send(HistoryWindowMsg{From: previewed, HasNewer: true, Messages: []Message{{ID: "x", StoreID: 1, Author: "Bob", Content: "x", SentAt: ts(13, 9, 0)}}})
				d.send(msg)
				if got := previewedChat(t, d.m).LastMessage; got != tc.want {
					t.Errorf("the preview is %q, want %q", got, tc.want)
				}
				if n := len(d.m.currentMessages()); n != 1 {
					t.Errorf("%d messages are loaded, want the one alone", n)
				}
			})
		}
	}
}
