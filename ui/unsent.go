package ui

import (
	"maps"
	"slices"
	"time"
)

// unsent reports whether msg is ours and not in the history: queued, failed
// or on its way. No history window brings it.
func (msg Message) unsent() bool {
	return msg.IsMe && msg.LocalID != "" && msg.ID == "" && msg.StoreID == 0
}

// unsentOf is the unsent messages among msgs.
func unsentOf(msgs []Message) []Message {
	var unsent []Message
	for _, msg := range msgs {
		if msg.unsent() {
			unsent = append(unsent, msg)
		}
	}
	return unsent
}

// timeSlot is where storage orders one sent at sentAt among msgs: by second,
// after every message of the same one.
func timeSlot(msgs []Message, sentAt time.Time) int {
	i := len(msgs)
	for i > 0 && msgs[i-1].SentAt.Unix() > sentAt.Unix() {
		i--
	}
	return i
}

// placeUnsent puts unsent among the messages of a history window by time.
// aside are the ones beyond an end of it with more history that way.
func placeUnsent(window, unsent []Message, hasOlder, hasNewer bool) (shown, aside []Message) {
	shown = window
	for _, msg := range unsent {
		i := timeSlot(shown, msg.SentAt)
		if len(shown) > 0 && (hasOlder && i == 0 || hasNewer && i == len(shown)) {
			aside = append(aside, msg)
			continue
		}
		shown = slices.Insert(shown, i, msg)
	}
	return shown, aside
}

// setAside makes msgs the chat's unsent messages not loaded (Model.unsent).
func (m *Model) setAside(key chatKey, msgs []Message) {
	if len(msgs) == 0 {
		delete(m.unsent, key)
		return
	}
	if m.unsent == nil {
		m.unsent = map[chatKey][]Message{}
	}
	m.unsent[key] = msgs
}

// takeAside takes the message ref names out of the chat's set aside.
func (m *Model) takeAside(key chatKey, ref msgRef) (msg Message, found bool) {
	aside := m.unsent[key]
	i := ref.index(aside)
	if i < 0 {
		return Message{}, false
	}
	msg = aside[i]
	m.setAside(key, slices.Delete(aside, i, i+1))
	return msg, true
}

// changeAside is changeMessage for a message set aside, its chat listed or
// hidden: one sent now is the history's to bring.
func (m *Model) changeAside(key chatKey, ref msgRef, change func(*Message)) (cmd Cmd, found bool) {
	aside := m.unsent[key]
	i := ref.index(aside)
	if i < 0 {
		return nil, false
	}
	change(&aside[i])
	msg := aside[i]
	if !msg.unsent() {
		m.setAside(key, slices.Delete(aside, i, i+1))
	}
	chatIdx := m.chatIndexByAddress(key.accountIdx, key.address)
	if chatIdx < 0 {
		return nil, true
	}
	chat, preview := &m.accounts[key.accountIdx].Chats[chatIdx], NewestPreview(msg)
	if msg.SentAt.Unix() < chat.LastActivity.Unix() || chat.LastMessage == preview {
		return nil, true
	}
	chat.LastMessage = preview
	return m.sortChatsByActivity(key.accountIdx), true
}

// forgetAside drops what's set aside of an account's chats.
func (m *Model) forgetAside(accountIdx int) {
	maps.DeleteFunc(m.unsent, func(key chatKey, _ []Message) bool { return key.accountIdx == accountIdx })
}
