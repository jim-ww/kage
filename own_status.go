package main

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
)

// ownStatus is an account's status as the user chose it, and as the server
// was last told it.
type ownStatus struct {
	chosen atomic.Pointer[ui.Presence] // nil: what the config had at the start

	mu   sync.Mutex   // held while telling, so the last told is the last chosen
	told ui.Presence  // offline for nothing yet
	on   *xmpp.Client // whose stream told is about, nil for none yet
}

func (s *accountSession) status() ui.Presence {
	if p := s.own.chosen.Load(); p != nil {
		return *p
	}
	return accountStatus(s.account.Status)
}

// sendInitialPresence announces us on a new stream as the account's status
// says, invisible included: after the roster is fetched, so the presence
// the server sends back in return finds it (RFC 6121 §2.2).
func (s *accountSession) sendInitialPresence(ctx context.Context, client *xmpp.Client) {
	// A new stream starts active (XEP-0352 §3): with no window focused,
	// the server can hold back what isn't urgent from the start.
	if !clientFocus.anyFocused() {
		if err := client.SetActive(ctx, false); err != nil {
			slog.Debug("telling the server we're inactive", "jid", s.account.JID, "err", err)
		}
	}
	s.own.mu.Lock()
	defer s.own.mu.Unlock()
	s.own.told, s.own.on = ui.PresenceOffline, client
	status := s.status()
	if status == ui.PresenceOffline {
		return // chosen since: it's about to be closed
	}
	var err error
	if status == ui.PresenceInvisible && client.InvisibleSupported(ctx) {
		err = client.SetInvisible(ctx, true)
	} else {
		err = client.SetPresence(ctx, presenceShow(status))
	}
	if err != nil {
		slog.Warn("sending initial presence", "jid", s.account.JID, "status", status, "err", err)
		return
	}
	s.own.told = status
}

// tellStatus tells the server and our rooms the status chosen, if it's news.
// A stream without its initial presence gets it with that.
func (s *accountSession) tellStatus(ctx context.Context, client *xmpp.Client) error {
	s.own.mu.Lock()
	defer s.own.mu.Unlock()
	status := s.status()
	if s.own.on != client || s.own.told == status || status == ui.PresenceOffline {
		return nil
	}
	if status == ui.PresenceInvisible {
		if err := client.SetInvisible(ctx, s.own.told == ui.PresenceOffline); err != nil {
			return err
		}
	} else {
		show := presenceShow(status)
		if err := client.SetPresence(ctx, show); err != nil {
			return err
		}
		s.presenceToRooms(ctx, client, show)
	}
	s.own.told = status
	return nil
}

// resumeStatus carries the status told on prev over to client, which resumed
// its stream: the server kept it, and is only told one chosen since
// (XEP-0198 §5).
func (s *accountSession) resumeStatus(ctx context.Context, prev, client *xmpp.Client) {
	s.own.mu.Lock()
	kept := s.own.on == prev
	if kept {
		s.own.on = client
	}
	s.own.mu.Unlock()
	if !kept {
		s.sendInitialPresence(ctx, client)
		return
	}
	if err := s.tellStatus(ctx, client); err != nil {
		slog.Warn("sending the status chosen while disconnected", "jid", s.account.JID, "err", err)
	}
}

// refreshOwnPhoto learns our vCard photo's hash, which our presence
// carries (XEP-0153), and sends our presence again if it changed.
func (s *accountSession) refreshOwnPhoto(ctx context.Context, client *xmpp.Client) {
	changed, err := client.RefreshOwnPhoto(ctx)
	if err != nil {
		slog.Debug("fetching own vCard photo", "jid", s.account.JID, "err", err)
		return
	}
	s.own.mu.Lock()
	defer s.own.mu.Unlock()
	visible := s.own.told != ui.PresenceOffline && s.own.told != ui.PresenceInvisible
	if !changed || s.own.on != client || !visible {
		return
	}
	show := presenceShow(s.own.told)
	if err := client.SetPresence(ctx, show); err != nil {
		slog.Warn("sending presence with our photo", "jid", s.account.JID, "err", err)
		return
	}
	s.presenceToRooms(ctx, client, show)
}

// goOffline has s offline, once the server confirmed what was sent or that's
// marked failed.
func (s *accountSession) goOffline(a *adapter) {
	s.closing.Lock()
	defer s.closing.Unlock()
	client := s.wantOffline()
	if client == nil {
		return
	}
	s.settle(a.srv)
	if err := client.Close(); err != nil {
		slog.Warn("closing while going offline", "jid", s.account.JID, "err", err)
	}
}
