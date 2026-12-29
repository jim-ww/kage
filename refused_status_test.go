package main

import (
	"strings"
	"testing"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/ui"
)

// refuseInvisible has the server refuse XEP-0186's invisible command, each
// time once before returns, to an account in the config.
func (o *onlineAccount) refuseInvisible(t *testing.T, before func()) {
	t.Helper()
	if err := config.WriteAccount(o.a.cfgPath, config.Account{JID: fakeUser, PasswordCmd: "true"}); err != nil {
		t.Fatal(err)
	}
	o.srv.answer = func(iq fakeStanza) (string, bool) {
		if !strings.HasPrefix(iq.Inner, "<invisible ") {
			return "", false
		}
		before()
		return iq.fail("not-allowed"), true
	}
}

// wantStatus checks the account's status, the one it starts with next time
// included.
func (o *onlineAccount) wantStatus(t *testing.T, s *accountSession, want ui.Presence) {
	t.Helper()
	if got := s.status(); got != want {
		t.Errorf("the status is %q, want %q", presenceNames[got], presenceNames[want])
	}
	cfg, err := config.Load(o.a.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Accounts) != 1 || cfg.Accounts[0].Status != presenceNames[want] {
		t.Errorf("saved as %+v, want %q", cfg.Accounts, presenceNames[want])
	}
}

// TestRefusedStatusDropped: a status the server refuses leaves the one it
// has us in, on the next stream too.
func TestRefusedStatusDropped(t *testing.T) {
	o := newOnlineAccount(t)
	o.refuseInvisible(t, func() {})
	s := o.startAs(t, ui.PresenceDND)
	if err := o.a.SetAccountStatus(0, ui.PresenceInvisible); err == nil {
		t.Error("a refused status is taken for set")
	}
	o.wantStatus(t, s, ui.PresenceDND)

	o.srv.drop()
	o.awaitOnline(t)
	o.handlesEvents(t, "back")
	o.told(t, "dnd", "invisible", "dnd")
}

// TestRefusedStatusKeepsNewer: a status chosen while the server is refusing
// the one before stands.
func TestRefusedStatusKeepsNewer(t *testing.T) {
	o := newOnlineAccount(t)
	asked, refuse := make(chan struct{}), make(chan struct{})
	o.refuseInvisible(t, func() { asked <- struct{}{}; <-refuse })
	s := o.startAs(t, ui.PresenceDND)

	refused, chosen := make(chan error, 1), make(chan error, 1)
	go func() { refused <- o.a.SetAccountStatus(0, ui.PresenceInvisible) }()
	<-asked
	go func() { chosen <- o.a.SetAccountStatus(0, ui.PresenceAway) }()
	eventually(t, comeOnlineWait, "away is chosen", func() bool { return s.status() == ui.PresenceAway })
	close(refuse)
	if err := <-refused; err == nil {
		t.Error("a refused status is taken for set")
	}
	if err := <-chosen; err != nil {
		t.Fatal(err)
	}
	o.wantStatus(t, s, ui.PresenceAway)
	o.told(t, "dnd", "invisible", "away")
}

// TestStatusRefusedOnceBack: a status chosen while reconnecting is shown as
// set; refused once we're back, the TUIs are told the one we have, and why.
func TestStatusRefusedOnceBack(t *testing.T) {
	o := newOnlineAccount(t)
	o.srv.managed = true
	o.refuseInvisible(t, func() {})
	srv, events := attachedClient(t)
	o.a.srv = srv
	s := o.startAs(t, ui.PresenceDND)
	o.loseConnection(t, s)
	o.choose(t, ui.PresenceInvisible)

	var shown []ui.Presence
	timeout := time.After(comeOnlineWait)
	for noticed := false; !noticed; {
		select {
		case ev := <-events:
			switch ev := ev.(type) {
			case ui.AccountStatusChangedMsg:
				shown = append(shown, ev.Status)
			case ui.NoticeMsg:
				noticed = strings.Contains(ev.Text, "status")
			}
		case <-timeout:
			t.Fatal("the refusal wasn't told")
		}
	}
	if len(shown) != 2 || shown[0] != ui.PresenceInvisible || shown[1] != ui.PresenceDND {
		t.Errorf("shown as %v, want invisible, then dnd", shown)
	}
	o.wantStatus(t, s, ui.PresenceDND)
}

// TestStatusRefusedAtFirst: with no status of this stream's to go back to,
// the one chosen stays: going online instead would show us.
func TestStatusRefusedAtFirst(t *testing.T) {
	o := newOnlineAccount(t)
	o.refuseInvisible(t, func() {})
	s := o.startAs(t, ui.PresenceInvisible)
	if err := o.a.SetAccountStatus(0, ui.PresenceInvisible); err == nil {
		t.Error("a refused status is taken for set")
	}
	o.wantStatus(t, s, ui.PresenceInvisible)
	o.told(t, "invisible", "invisible")
}
