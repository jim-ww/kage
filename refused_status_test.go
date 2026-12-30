package main

import (
	"errors"
	"slices"
	"strings"
	"sync/atomic"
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
		if strings.Contains(iq.Inner, "vcard-temp") {
			// No photo learned, or our presence is sent again for it.
			return iq.fail("internal-server-error"), true
		}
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
	asked, refuse := make(chan struct{}, 10), make(chan struct{})
	o.refuseInvisible(t, func() { asked <- struct{}{}; <-refuse })
	s := o.startAs(t, ui.PresenceDND)

	refused, chosen := make(chan error, 1), make(chan error, 1)
	go func() { refused <- o.a.SetAccountStatus(0, ui.PresenceInvisible) }()
	eventually(t, comeOnlineWait, "invisible is asked for", func() bool { return len(asked) > 0 })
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

// TestInvisibleImpossible: on a new stream of a server that can't hide us,
// the account goes offline, saying why, without having shown us; choosing
// another status brings it back.
func TestInvisibleImpossible(t *testing.T) {
	ways := map[string]struct {
		told  []string // before, but for going offline
		reach func(t *testing.T, o *onlineAccount)
	}{
		"first connect": {nil, func(t *testing.T, o *onlineAccount) {
			o.account.Status = presenceNames[ui.PresenceInvisible]
			o.start(t)
		}},
		"new stream": {[]string{"dnd"}, func(t *testing.T, o *onlineAccount) {
			s := o.startAs(t, ui.PresenceDND)
			o.loseConnection(t, s)
			o.choose(t, ui.PresenceInvisible)
		}},
		"back from offline": {[]string{"dnd"}, func(t *testing.T, o *onlineAccount) {
			o.startAs(t, ui.PresenceDND)
			o.choose(t, ui.PresenceOffline)
			if err := o.a.SetAccountStatus(0, ui.PresenceInvisible); !errors.Is(err, errCantHide) {
				t.Errorf("choosing invisible: %v", err)
			}
		}},
	}
	for way, tc := range ways {
		t.Run(way, func(t *testing.T) {
			o := newOnlineAccount(t)
			o.a.queries = o.db
			o.a.cfgAccounts = []config.Account{o.account}
			o.refuseInvisible(t, func() {})
			tc.reach(t, o)

			listed := func() ui.Account { return (&daemonServer{a: o.a}).listAccounts()[0] }
			eventually(t, comeOnlineWait, "it says why it's offline", func() bool {
				return strings.Contains(listed().ConnectError, errCantHide.Error())
			})
			if got := listed().Status; got != ui.PresenceOffline {
				t.Errorf("listed as %q, want offline", presenceNames[got])
			}
			s, _ := o.a.session(0)
			eventually(t, comeOnlineWait, "the connection is closed", func() bool { return s.client.Load().Closed() })
			shown := slices.DeleteFunc(o.srv.toldStatuses(), func(s string) bool { return s == "unavailable" })
			if want := append(tc.told, "invisible"); !slices.Equal(shown, want) {
				t.Errorf("the server was told %q, want %q", shown, want)
			}

			o.choose(t, ui.PresenceAway)
			o.awaitOnline(t)
			o.handlesEvents(t, "back")
			if got := listed(); got.ConnectError != "" || got.Status != ui.PresenceAway {
				t.Errorf("back online it's listed as %q, error %q", presenceNames[got.Status], got.ConnectError)
			}
			o.wantStatus(t, s, ui.PresenceAway)
		})
	}
}

// TestStatusChosenWhileRefusedAtFirst: another status chosen while a new
// stream is being refused invisibility keeps the account online.
func TestStatusChosenWhileRefusedAtFirst(t *testing.T) {
	o := newOnlineAccount(t)
	asked, refuse := make(chan struct{}, 10), make(chan struct{})
	o.refuseInvisible(t, func() { asked <- struct{}{}; <-refuse })
	o.account.Status = presenceNames[ui.PresenceInvisible]
	o.start(t)
	eventually(t, comeOnlineWait, "invisible is asked for", func() bool { return len(asked) > 0 })
	s, err := o.a.session(0)
	if err != nil {
		t.Fatal(err)
	}
	chosen := make(chan error, 1)
	go func() { chosen <- o.a.SetAccountStatus(0, ui.PresenceAway) }()
	eventually(t, comeOnlineWait, "away is chosen", func() bool { return s.status() == ui.PresenceAway })
	close(refuse)
	if err := <-chosen; err != nil {
		t.Fatal(err)
	}
	o.handlesEvents(t, "online")
	o.wantStatus(t, s, ui.PresenceAway)
	o.told(t, "invisible", "away")
}

// TestInvisibleRefusedForNow: a server that can't hide us just now is asked
// again, the account online unseen meanwhile; it goes offline only once
// refused for good, or every time.
func TestInvisibleRefusedForNow(t *testing.T) {
	retries := hideRetries
	t.Cleanup(func() { hideRetries = retries })
	hideRetries = []time.Duration{10 * time.Millisecond, 10 * time.Millisecond, 10 * time.Millisecond}

	const forNow = `<error type='wait'><resource-constraint xmlns='urn:ietf:params:xml:ns:xmpp-stanzas'/></error>`
	const forGood = `<error type='cancel'><not-allowed xmlns='urn:ietf:params:xml:ns:xmpp-stanzas'/></error>`
	for name, tc := range map[string]struct {
		answers []string // to each time it's asked, the last from then on, "" for yes
		asked   int
		online  bool
	}{
		"then hidden":               {[]string{forNow, forNow, ""}, 3, true},
		"broken, not to be retried": {[]string{`<error type='cancel'><internal-server-error xmlns='urn:ietf:params:xml:ns:xmpp-stanzas'/></error>`}, 1, false},
		"then refused for good":     {[]string{forNow, forGood}, 2, false},
		"every time":                {[]string{forNow}, 4, false},
	} {
		t.Run(name, func(t *testing.T) {
			o := newOnlineAccount(t)
			o.refuseInvisible(t, func() {})
			inner := o.srv.answer
			var asked atomic.Int32
			o.srv.answer = func(iq fakeStanza) (string, bool) {
				if !strings.HasPrefix(iq.Inner, "<invisible ") {
					return inner(iq)
				}
				n := int(asked.Add(1))
				if answer := tc.answers[min(n, len(tc.answers))-1]; answer != "" {
					return iq.reply("error", answer), true
				}
				return iq.result(""), true
			}
			o.account.Status = presenceNames[ui.PresenceInvisible]
			o.start(t)
			var s *accountSession
			eventually(t, comeOnlineWait, "it's settled", func() bool {
				s, _ = o.a.session(0)
				if s == nil || int(asked.Load()) < tc.asked {
					return false
				}
				return tc.online && !s.unannounced() || !tc.online && s.status() == ui.PresenceOffline
			})
			if got := int(asked.Load()); got != tc.asked {
				t.Errorf("asked %d times, want %d", got, tc.asked)
			}
			if tc.online {
				o.handlesEvents(t, "hidden")
				if s.status() != ui.PresenceInvisible {
					t.Errorf("the status is %q", presenceNames[s.status()])
				}
			} else {
				eventually(t, comeOnlineWait, "the connection is closed", func() bool { return s.client.Load().Closed() })
			}
			for _, told := range o.srv.toldStatuses() {
				if told != "invisible" && told != "unavailable" {
					t.Errorf("the server was told %q: we were seen", told)
				}
			}
		})
	}
}
