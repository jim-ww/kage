package main

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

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
	defer s.lockChatStateOrder(to)()
	if s.chatStateSent(to) == state {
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
	defer s.lockChatStateOrder(to)()
	id, err := client.Send(ctx, to, body, opts)
	if err == nil && opts.ChatStateActive {
		s.setChatStateSent(to, xmpp.ChatStateActive)
	}
	return id, err
}

// lockChatStateOrder keeps what to is sent, and what's noted of it, in one
// order until the returned func is called. Per chat: sending to one may
// wait for its answer to a question.
func (s *accountSession) lockChatStateOrder(to string) (unlock func()) {
	return s.chatStateOrder.lock(to)
}

// chatLocks is a lock per chat, made on first use.
type chatLocks struct{ mus sync.Map } // chat -> *sync.Mutex

func (l *chatLocks) lock(chat string) (unlock func()) {
	v, _ := l.mus.LoadOrStore(chat, new(sync.Mutex))
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// chatStateSent is the chat state to was last told, "" for active.
func (s *accountSession) chatStateSent(to string) xmpp.ChatState {
	s.chatStatesSentMu.Lock()
	defer s.chatStatesSentMu.Unlock()
	return s.chatStatesSent[to]
}

// setChatStateSent notes state as to's.
func (s *accountSession) setChatStateSent(to string, state xmpp.ChatState) {
	s.chatStatesSentMu.Lock()
	defer s.chatStatesSentMu.Unlock()
	if state == xmpp.ChatStateActive {
		delete(s.chatStatesSent, to)
		return
	}
	if s.chatStatesSent == nil {
		s.chatStatesSent = map[string]xmpp.ChatState{}
	}
	s.chatStatesSent[to] = state
}

// How long a chat no TUI shows waits before it's told we're inactive, then
// gone (XEP-0085 §2's suggested triggers).
var (
	chatInactiveAfter = 2 * time.Minute
	chatGoneAfter     = 10 * time.Minute
)

// chatFocusChanged follows the chat focusedChatKey key names (none for "")
// being shown or not after a TUI's focus changed.
func (a *adapter) chatFocusChanged(key string) {
	accountJID, address, ok := strings.Cut(key, "\x00")
	if !ok {
		return
	}
	a.mu.Lock()
	var s *accountSession
	for _, sess := range a.sessions {
		if sess != nil && sess.account.JID == accountJID {
			s = sess
		}
	}
	a.mu.Unlock()
	if s == nil {
		return
	}
	if clientFocus.chatVisible(key) {
		s.chatShown(address)
	} else {
		s.chatHidden(address)
	}
}

// chatAway is a chat no TUI shows, its timer telling it we're inactive,
// then gone.
type chatAway struct{ timer *time.Timer }

// chatShown is to's chat on screen again: we're active in it, if we'd said
// otherwise.
func (s *accountSession) chatShown(to string) {
	s.chatsAwayMu.Lock()
	if away := s.chatsAway[to]; away != nil {
		away.timer.Stop()
		delete(s.chatsAway, to)
	}
	s.chatsAwayMu.Unlock()

	last := s.chatStateSent(to)
	if last == xmpp.ChatStateInactive || last == xmpp.ChatStateGone {
		// In the background: this runs in a TUI's focus report, which a
		// starting TUI waits on before asking for its snapshot, and a write
		// to a stalled stream can take as long as it takes to notice.
		go s.sendAwayState(to, xmpp.ChatStateActive)
	}
}

// chatHidden is to's chat off every screen: after chatInactiveAfter it's
// told we're inactive, after chatGoneAfter gone - but a room never gone
// (XEP-0085 §5.5).
func (s *accountSession) chatHidden(to string) {
	s.chatsAwayMu.Lock()
	defer s.chatsAwayMu.Unlock()
	if s.chatsAway[to] != nil {
		return
	}
	if s.chatsAway == nil {
		s.chatsAway = map[string]*chatAway{}
	}
	away := &chatAway{}
	away.timer = time.AfterFunc(chatInactiveAfter, func() { s.awayFor(to, away, xmpp.ChatStateInactive) })
	s.chatsAway[to] = away
}

// awayFor tells to state, if away is still its chat's record, setting the
// timer for what comes next.
func (s *accountSession) awayFor(to string, away *chatAway, state xmpp.ChatState) {
	s.chatsAwayMu.Lock()
	current := s.chatsAway[to] == away
	if current && state == xmpp.ChatStateInactive && !s.isRoom(to) {
		away.timer = time.AfterFunc(chatGoneAfter-chatInactiveAfter, func() { s.awayFor(to, away, xmpp.ChatStateGone) })
	}
	s.chatsAwayMu.Unlock()
	if current {
		s.sendAwayState(to, state)
	}
}

// sendAwayState tells to state on its own, over the connection there is.
func (s *accountSession) sendAwayState(to string, state xmpp.ChatState) {
	client := s.client.Load()
	if client == nil || client.Closed() {
		return
	}
	if err := s.sendChatState(context.Background(), client, to, state); err != nil {
		slog.Warn("sending chat state", "to", to, "state", state, "err", err)
	}
}
