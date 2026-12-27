package main

import (
	"context"
	"errors"
	"log/slog"
	"slices"

	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
)

// sentChange is an edit, reaction or retraction of ours, as it was asked
// for: nothing stored says it was sent, to send it again by.
type sentChange struct {
	to, body string
	opts     ui.SendOptions
}

// changedID is the message a send with opts changes, "" for a new message.
func changedID(opts ui.SendOptions) string {
	switch {
	case opts.ReactionTargetID != "":
		return opts.ReactionTargetID
	case opts.RetractID != "":
		return opts.RetractID
	}
	return opts.ReplaceID
}

// sameChange reports whether a and b, sends to one chat, change the same
// thing, the later one making the other moot.
func sameChange(a, b ui.SendOptions) bool {
	return changedID(a) != "" && a.ReactionTargetID == b.ReactionTargetID && a.RetractID == b.RetractID && a.ReplaceID == b.ReplaceID
}

// noteSentChange keeps c, sent on client as stanza id, until the server
// acknowledges it.
func (s *accountSession) noteSentChange(client *xmpp.Client, id string, c sentChange) {
	s.keepSentChange(id, c)
	// Checked after: the acknowledgement may have come first.
	if !client.AwaitsAck(id) {
		s.dropSentChange(id)
	}
}

func (s *accountSession) keepSentChange(id string, c sentChange) {
	s.sentChangesMu.Lock()
	defer s.sentChangesMu.Unlock()
	if s.sentChanges == nil {
		s.sentChanges = map[string]sentChange{}
	}
	s.sentChanges[id] = c
}

func (s *accountSession) dropSentChange(id string) {
	s.sentChangesMu.Lock()
	defer s.sentChangesMu.Unlock()
	delete(s.sentChanges, id)
}

func (s *accountSession) sentChange(id string) (sentChange, bool) {
	s.sentChangesMu.Lock()
	defer s.sentChangesMu.Unlock()
	c, ok := s.sentChanges[id]
	return c, ok
}

// withoutMoot is unacked, oldest first, less the changes a later one there
// makes moot: sent again after it, an old edit would win.
func (s *accountSession) withoutMoot(unacked []xmpp.SentMessage) []xmpp.SentMessage {
	var out []xmpp.SentMessage
	for i, m := range unacked {
		c, ok := s.sentChange(m.ID)
		if ok && slices.ContainsFunc(unacked[i+1:], func(later xmpp.SentMessage) bool {
			l, ok := s.sentChange(later.ID)
			return ok && l.to == c.to && sameChange(l.opts, c.opts)
		}) {
			s.dropSentChange(m.ID)
			continue
		}
		out = append(out, m)
	}
	return out
}

// requeueChange queues the change sent as stanza id, which may never have
// reached the server, to be sent anew: making one twice does no harm. Not
// if a later one is queued already, or what it changes is among failed,
// the messages that didn't get there either.
func (s *accountSession) requeueChange(ctx context.Context, id string, c sentChange, failed []string) {
	s.dropSentChange(id)
	if slices.Contains(failed, changedID(c.opts)) {
		return
	}
	queued, err := s.loadOutbox(ctx)
	if err != nil {
		slog.Warn("loading outbox", "jid", s.account.JID, "err", err)
	}
	if slices.ContainsFunc(queued, func(q queuedSend) bool { return q.to == c.to && sameChange(q.opts, c.opts) }) {
		return
	}
	if err := s.queueSend(ctx, c.to, c.body, c.opts); !errors.Is(err, ui.ErrQueued) {
		slog.Warn("queuing an unacknowledged change again", "jid", s.account.JID, "to", c.to, "err", err)
	}
}
