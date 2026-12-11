package main

import (
	"context"

	"github.com/jim-ww/kage/xmpp"
)

// sendChatState tells chat to our state on its own (XEP-0085), if chat
// states go there, and only when it's news: never the same standalone state
// twice in a row, nor <active/> to a chat already told it (§5.3, §5.6).
func (s *accountSession) sendChatState(ctx context.Context, client *xmpp.Client, to string, state xmpp.ChatState) error {
	opts, ok := s.chatStateOptions(to)
	if !ok {
		return nil
	}
	s.chatStatesSentMu.Lock()
	defer s.chatStatesSentMu.Unlock()
	if s.chatStatesSent[to] == state {
		return nil
	}
	if err := client.SendChatState(ctx, to, state, opts); err != nil {
		return err
	}
	s.setChatStateSent(to, state)
	return nil
}

// sendContent sends a content message, noting the <active/> it carries.
func (s *accountSession) sendContent(ctx context.Context, client *xmpp.Client, to, body string, opts xmpp.SendOptions) (string, error) {
	s.chatStatesSentMu.Lock()
	defer s.chatStatesSentMu.Unlock()
	id, err := client.Send(ctx, to, body, opts)
	if err == nil && opts.ChatStateActive {
		s.setChatStateSent(to, xmpp.ChatStateActive)
	}
	return id, err
}

// setChatStateSent notes state as to's; chatStatesSentMu is held.
func (s *accountSession) setChatStateSent(to string, state xmpp.ChatState) {
	if state == xmpp.ChatStateActive {
		delete(s.chatStatesSent, to)
		return
	}
	if s.chatStatesSent == nil {
		s.chatStatesSent = map[string]xmpp.ChatState{}
	}
	s.chatStatesSent[to] = state
}
