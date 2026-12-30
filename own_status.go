package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"mellium.im/xmpp/stanza"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/daemon"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
)

// ownStatus is an account's status as the user chose it, and as the server
// was last told it.
type ownStatus struct {
	chosen   atomic.Pointer[ui.Presence] // nil: what the config had at the start
	choosing sync.Mutex                  // held while changing chosen, so the one saved is the same
	// whyOffline is why the account went offline by itself, nil if it didn't.
	whyOffline atomic.Pointer[string]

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
//
// Invisible on a server that can't hide us, it takes the account offline
// instead of showing us, and returns errCantHide. One that can't just now is
// asked again meanwhile (hideLater).
func (s *accountSession) sendInitialPresence(ctx context.Context, a *adapter, client *xmpp.Client) error {
	// A new stream starts active (XEP-0352 §3): with no window focused,
	// the server can hold back what isn't urgent from the start.
	if !clientFocus.anyFocused() {
		if err := client.SetActive(ctx, false); err != nil {
			slog.Debug("telling the server we're inactive", "jid", s.account.JID, "err", err)
		}
	}
	status, err := s.announce(ctx, client)
	if err == nil {
		return nil
	}
	slog.Warn("sending initial presence", "jid", s.account.JID, "status", status, "err", err)
	if refused := (stanza.Error{}); status == ui.PresenceInvisible && errors.As(err, &refused) {
		if refusedForNow(err) {
			go s.hideLater(ctx, a, client)
			return nil
		}
		return a.leaveUnhidden(s, refused)
	}
	return nil
}

// announce tells the server the account's status as a new stream's first.
func (s *accountSession) announce(ctx context.Context, client *xmpp.Client) (status ui.Presence, err error) {
	s.own.mu.Lock()
	defer s.own.mu.Unlock()
	s.own.told, s.own.on = ui.PresenceOffline, client
	status = s.status()
	switch status {
	case ui.PresenceOffline:
		return status, nil // chosen since: it's about to be closed
	case ui.PresenceInvisible:
		// Asked for first, as XEP-0186 has it, but sent whatever the answer: a
		// server without it refuses, where one slow to answer may have it.
		client.InvisibleSupported(ctx)
		err = client.SetInvisible(ctx, true)
	default:
		err = client.SetPresence(ctx, presenceShow(status))
	}
	if err == nil {
		s.own.told = status
	}
	return status, err
}

// hideRetries is how long to wait before each time a server that couldn't
// make us invisible is asked again.
var hideRetries = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second}

// refusedForNow reports whether err is the server failing at what may work
// if tried again (RFC 6120 §8.3.2), rather than it saying no.
func refusedForNow(err error) bool {
	var refused stanza.Error
	return errors.As(err, &refused) && (refused.Type == stanza.Wait || refused.Condition == stanza.InternalServerError)
}

// hideLater asks client's server again to make us invisible, no presence
// having been sent on its stream: nobody sees us meanwhile. Refused for good,
// or every time, s goes offline. It's over once another status is told or the
// stream has ended: the next one starts anew.
func (s *accountSession) hideLater(ctx context.Context, a *adapter, client *xmpp.Client) {
	var err error
	for _, wait := range hideRetries {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if client.Ended() {
			return
		}
		if err = s.tellStatus(ctx, client); !refusedForNow(err) {
			break
		}
	}
	if err == nil {
		return
	}
	slog.Warn("going invisible", "jid", s.account.JID, "err", err)
	if refused := (stanza.Error{}); errors.As(err, &refused) {
		_ = a.leaveUnhidden(s, refused)
	}
}

// errCantHide is an account taken offline as its server can't make it
// invisible. The chat list has room for only its first words.
var errCantHide = errors.New("invisible refused by the server, choose another status")

// leaveUnhidden takes s, refused invisibility before anyone saw us, offline
// until another status is chosen. The one saved stays, for the next start.
func (a *adapter) leaveUnhidden(s *accountSession, refused stanza.Error) error {
	s.own.choosing.Lock()
	defer s.own.choosing.Unlock()
	if s.status() != ui.PresenceInvisible {
		return nil // chosen since, and told by who chose it
	}
	err := fmt.Errorf("%w (%s)", errCantHide, refused.Condition)
	offline, why := ui.PresenceOffline, err.Error()
	s.own.chosen.Store(&offline)
	s.own.whyOffline.Store(&why)
	s.goOffline(a)
	broadcast(a.srv, ui.AccountStatusChangedMsg{Index: s.accountIdx, Status: offline})
	broadcast(a.srv, ui.AccountConnectErrorMsg{Index: s.accountIdx, Err: wireError(why)})
	return err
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
func (s *accountSession) resumeStatus(ctx context.Context, a *adapter, prev, client *xmpp.Client) {
	s.own.mu.Lock()
	kept := s.own.on == prev
	if kept {
		s.own.on = client
	}
	s.own.mu.Unlock()
	if !kept {
		_ = s.sendInitialPresence(ctx, a, client) // offline by now, if refused
		return
	}
	chosen := s.status()
	err := s.tellStatus(ctx, client)
	if err != nil {
		slog.Warn("sending the status chosen while disconnected", "jid", s.account.JID, "err", err)
	}
	if chosen == ui.PresenceInvisible && refusedForNow(err) && s.unannounced() {
		go s.hideLater(ctx, a, client) // the stream before was still being asked
		return
	}
	if statusRefused(client, err) && a.dropRefusedStatus(s, chosen) {
		// Shown as set since it was chosen.
		broadcast(a.srv, ui.AccountStatusChangedMsg{Index: s.accountIdx, Status: s.status()})
		broadcast(a.srv, ui.NoticeMsg{Text: "setting " + s.account.JID + "'s status: " + err.Error()})
	}
}

// unannounced reports whether the server was told no status of ours yet.
func (s *accountSession) unannounced() bool {
	s.own.mu.Lock()
	defer s.own.mu.Unlock()
	return s.own.told == ui.PresenceOffline
}

// statusRefused reports whether err, telling client's server a status, is
// more than the stream having ended: then it's told on the next one.
func statusRefused(client *xmpp.Client, err error) bool {
	if refused := (stanza.Error{}); errors.As(err, &refused) {
		return true
	}
	return err != nil && !writeLost(client)
}

// chooseStatus makes status s's own from now on, and saves it.
func (a *adapter) chooseStatus(s *accountSession, status ui.Presence) error {
	s.own.choosing.Lock()
	defer s.own.choosing.Unlock()
	return a.saveStatus(s, status)
}

// dropRefusedStatus goes back from refused to the status the server has us
// in, unless another was chosen since, or this stream has none yet.
func (a *adapter) dropRefusedStatus(s *accountSession, refused ui.Presence) (dropped bool) {
	s.own.mu.Lock()
	told := s.own.told
	s.own.mu.Unlock()
	s.own.choosing.Lock()
	defer s.own.choosing.Unlock()
	if told == ui.PresenceOffline || told == refused || s.status() != refused {
		return false
	}
	if err := a.saveStatus(s, told); err != nil {
		slog.Warn("saving the status kept", "jid", s.account.JID, "status", told, "err", err)
		s.own.chosen.Store(&told)
	}
	return true
}

// saveStatus is chooseStatus with s.own.choosing held.
func (a *adapter) saveStatus(s *accountSession, status ui.Presence) error {
	if err := config.SetAccountStatus(a.cfgPath, s.account.JID, presenceNames[status]); err != nil {
		return err
	}
	s.own.chosen.Store(&status)
	s.own.whyOffline.Store(nil)
	// Best-effort reload of config.toml (see daemon.SignalReload).
	if err := daemon.SignalReload(); err != nil {
		slog.Warn("signaling daemon to reload after status change", "err", err)
	}
	return nil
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
