package main

import (
	"context"
	"log/slog"
	"slices"
	"strconv"
	"time"

	"github.com/jim-ww/kage/ipc"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
)

// reactionBounceWindow is how long a reaction of ours is kept in case an
// error answers it.
const reactionBounceWindow = 5 * time.Minute

// sentReaction is a reaction of ours: the set sent on target in chat, and
// ours before it.
type sentReaction struct {
	chat, target string
	prev, sent   []string
	at           time.Time
}

// noteSentReaction keeps the reaction we sent as stanza id, dropping
// those too old to bounce.
func (s *accountSession) noteSentReaction(id string, r sentReaction) {
	s.sentReactionsMu.Lock()
	defer s.sentReactionsMu.Unlock()
	if s.sentReactions == nil {
		s.sentReactions = map[string]sentReaction{}
	}
	for k, v := range s.sentReactions {
		if time.Since(v.at) > reactionBounceWindow {
			delete(s.sentReactions, k)
		}
	}
	r.at = time.Now()
	s.sentReactions[id] = r
}

// revertBouncedReaction puts our reactions on a message back as they were
// before the reaction ev bounced, unless we changed them since (XEP-0444
// §3.3). It reports whether ev was a reaction of ours.
func (s *accountSession) revertBouncedReaction(ctx context.Context, srv *ipc.Server, accountIdx int, ev xmpp.MessageBouncedEvent) bool {
	s.sentReactionsMu.Lock()
	r, ok := s.sentReactions[ev.ID]
	delete(s.sentReactions, ev.ID)
	s.sentReactionsMu.Unlock()
	if !ok {
		return false
	}
	slog.Warn("reaction not taken", "jid", s.account.JID, "to", ev.From, "reason", ev.Reason)
	if !sameReactions(ownReactions(ctx, s, r.chat, r.target), r.sent) {
		return true
	}
	if _, err := replaceReactions(ctx, s, r.chat, r.target, meReactorJID, r.prev, time.Time{}); err != nil {
		slog.Warn("reverting our reactions", "err", err)
	}
	broadcast(srv, ui.MessageReactionsMsg{
		AccountIdx: accountIdx,
		From:       r.chat,
		MessageID:  r.target,
		Reactions:  loadReactionsForMessage(ctx, s, r.chat, r.target),
	})
	return true
}

// ownReactions is our reaction set on msgID in chatAddr.
func ownReactions(ctx context.Context, s *accountSession, chatAddr, msgID string) []string {
	rows, err := s.db.ListReactionsForMessage(ctx, storage.ListReactionsForMessageParams{
		AccountJid: s.account.JID, RosterJid: chatAddr, IDAttr: msgID,
	})
	if err != nil {
		slog.Warn("loading our reactions", "message_id", msgID, "err", err)
		return nil
	}
	var own []string
	for _, r := range rows {
		if r.Fromjid == meReactorJID {
			own = append(own, r.Emoji)
		}
	}
	return own
}

// sameReactions reports whether a and b hold the same emoji, in any order
// and however often.
func sameReactions(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(slices.Compact(a), slices.Compact(b))
}

// retireReactor sets apart the reactions on target in room that reactor, a
// nick known by nothing else, set before it was left: they're its previous
// holder's, which its next holder's don't replace (XEP-0444 §4.1).
func (s *accountSession) retireReactor(ctx context.Context, room, target, reactor string, left time.Time) {
	retired := reactor + "#" + strconv.FormatInt(left.UnixMilli(), 10)
	if err := s.db.RetireReactions(ctx, storage.RetireReactionsParams{
		RetiredJid: retired, AccountJid: s.account.JID, RosterJid: room, IDAttr: target, FromJid: reactor, BeforeMs: left.UnixMilli(),
	}); err != nil {
		slog.Warn("setting apart a nick's previous holder's reactions", "room", room, "err", err)
		return
	}
	if err := s.db.RetireReactor(ctx, storage.RetireReactorParams{
		RetiredJid: retired, AccountJid: s.account.JID, RosterJid: room, IDAttr: target, FromJid: reactor, BeforeMs: left.UnixMilli(),
	}); err != nil {
		slog.Warn("setting apart a nick's previous holder's reactions", "room", room, "err", err)
	}
}
