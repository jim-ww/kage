package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
)

// startAs connects the account with status, on a server that has XEP-0186
// and no photo of ours, so our presence isn't sent again for it.
func (o *onlineAccount) startAs(t *testing.T, status ui.Presence) *accountSession {
	t.Helper()
	inner := o.srv.answer
	o.srv.answer = func(iq fakeStanza) (string, bool) {
		if inner != nil {
			if reply, ok := inner(iq); ok {
				return reply, true
			}
		}
		switch {
		case strings.Contains(iq.Inner, "disco#info") && iq.To == fakeDomain:
			return iq.result(`<query xmlns='http://jabber.org/protocol/disco#info'><feature var='urn:xmpp:invisible:1'/></query>`), true
		case strings.Contains(iq.Inner, "vcard-temp"):
			return iq.fail("internal-server-error"), true
		}
		return "", false
	}
	o.account.Status = presenceNames[status]
	o.start(t)
	o.awaitOnline(t)
	o.handlesEvents(t, "started")
	s, err := o.a.session(0)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (o *onlineAccount) choose(t *testing.T, status ui.Presence) {
	t.Helper()
	if err := o.a.SetAccountStatus(0, status); err != nil {
		t.Fatalf("choosing %s: %v", presenceNames[status], err)
	}
}

func (o *onlineAccount) send(t *testing.T, body string) (id string) {
	t.Helper()
	id, err := o.a.Send(0, carol, body, ui.SendOptions{LocalID: "local " + body})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// told checks what the server was told of our status by now, a message
// sent after it having arrived.
func (o *onlineAccount) told(t *testing.T, want ...string) {
	t.Helper()
	o.send(t, "after the status")
	o.awaitMessage(t, carol, "after the status")
	if got := o.srv.toldStatuses(); !slices.Equal(got, want) {
		t.Errorf("the server was told %q, want %q", got, want)
	}
}

func (o *onlineAccount) stored(t *testing.T, id string) (acked, failed bool) {
	t.Helper()
	rows, err := o.db.ListMessagesByRoster(context.Background(), storage.ListMessagesByRosterParams{
		AccountJid: fakeUser, RosterJid: nullString(carol),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Idattr.String == id {
			return r.Serveracked, r.Sendfailed
		}
	}
	t.Fatalf("message %s isn't stored", id)
	return false, false
}

// loseConnection breaks the connection, the next one too, and waits until
// that's noticed: we're waiting to try again.
func (o *onlineAccount) loseConnection(t *testing.T, s *accountSession) {
	t.Helper()
	client := s.client.Load()
	o.srv.refuseNext(1)
	o.srv.drop()
	eventually(t, comeOnlineWait, "the connection is lost", client.Ended)
	eventually(t, comeOnlineWait, "the next one is refused", func() bool {
		o.srv.mu.Lock()
		defer o.srv.mu.Unlock()
		return o.srv.refuse == 0
	})
}

// TestGoingOfflineSettlesMessages: however the account is taken offline,
// what was sent just before is confirmed first, or marked failed.
func TestGoingOfflineSettlesMessages(t *testing.T) {
	leave := map[string]func(t *testing.T, o *onlineAccount, s *accountSession){
		"status": func(t *testing.T, o *onlineAccount, _ *accountSession) { o.choose(t, ui.PresenceOffline) },
		"removed": func(t *testing.T, o *onlineAccount, s *accountSession) {
			if err := config.WriteAccount(o.a.cfgPath, config.Account{JID: fakeUser, PasswordCmd: "true"}); err != nil {
				t.Fatal(err)
			}
			if err := o.a.dropAccount(s, 0); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, goOffline := range leave {
		for _, tc := range []struct {
			name                string
			managed, deaf, lost bool
		}{
			{name: "confirmed", managed: true},
			{name: "confirmed by a ping"},
			{name: "unconfirmed", managed: true, deaf: true},
			{name: "unconfirmed by a ping", deaf: true},
			{name: "reconnecting", managed: true, deaf: true, lost: true},
		} {
			t.Run(name+"/"+tc.name, func(t *testing.T) {
				o := newOnlineAccount(t)
				o.srv.managed = tc.managed
				s := o.startAs(t, ui.PresenceOnline)
				o.srv.setDeaf(tc.deaf)
				id := o.send(t, "just before")
				o.awaitMessage(t, carol, "just before")
				if tc.lost {
					o.loseConnection(t, s)
				}

				begun := time.Now()
				goOffline(t, o, s)
				took := time.Since(begun)

				eventually(t, comeOnlineWait, "it's stored as confirmed or failed", func() bool {
					acked, failed := o.stored(t, id)
					return acked || failed
				})
				if _, failed := o.stored(t, id); failed != tc.deaf {
					t.Errorf("failed: %v; the server confirms: %v", failed, !tc.deaf)
				}
				if (!tc.deaf || tc.lost) && took >= settleTimeout {
					t.Errorf("went offline in %v, with nothing to wait for", took)
				}
				if !s.client.Load().Closed() {
					t.Error("the connection is still open")
				}
			})
		}
	}
}

// TestQuickAcknowledgementIsStored: a message the server acknowledges as
// soon as it has it, maybe before it's stored here, ends up confirmed.
func TestQuickAcknowledgementIsStored(t *testing.T) {
	o := newOnlineAccount(t)
	o.srv.managed = true
	o.startAs(t, ui.PresenceOnline)
	var ids []string
	for range 60 {
		ids = append(ids, o.send(t, "quick"))
	}
	for _, id := range ids {
		eventually(t, comeOnlineWait, "message "+id+" is confirmed", func() bool {
			acked, _ := o.stored(t, id)
			return acked
		})
	}
}

// TestSendWhileGoingOffline:what's sent while the account goes offline
// waits for it to be online again, which may be asked for meanwhile.
func TestSendWhileGoingOffline(t *testing.T) {
	o := newOnlineAccount(t)
	o.srv.managed = true
	s := o.startAs(t, ui.PresenceOnline)
	o.srv.setDeaf(true)
	first := o.send(t, "first")
	o.awaitMessage(t, carol, "first")

	left := make(chan error, 1)
	go func() { left <- o.a.SetAccountStatus(0, ui.PresenceOffline) }()
	eventually(t, comeOnlineWait, "it's going offline", s.unwanted)
	if _, err := o.a.Send(0, carol, "second", ui.SendOptions{LocalID: "second"}); !errors.Is(err, ui.ErrQueued) {
		t.Errorf("sending meanwhile: %v, want it queued", err)
	}
	if q, err := s.loadOutbox(context.Background()); err != nil || len(q) != 1 {
		t.Errorf("queued: %d, %v, want the second", len(q), err)
	}
	before := s.client.Load()
	o.choose(t, ui.PresenceAway)
	if err := <-left; err != nil {
		t.Error(err)
	}
	if !before.Closed() || s.client.Load() == before {
		t.Error("online again on the connection being closed")
	}
	if _, failed := o.stored(t, first); !failed {
		t.Error("the first, never confirmed, isn't marked failed")
	}
	if got := o.sentBodies(t, carol, 1); got[0] != "second" {
		t.Errorf("sent %q once online again, want the second", got)
	}
	if got := o.srv.toldStatuses(); got[len(got)-1] != "away" {
		t.Errorf("the server was told %q, want away last", got)
	}
}

// TestStatusChosenWhileReconnecting: a status chosen while the connection
// is lost is told to the server once it's back; one it knows already isn't
// told again on a resumed stream (XEP-0198 §5).
func TestStatusChosenWhileReconnecting(t *testing.T) {
	for _, tc := range []struct {
		name      string
		managed   bool
		had, pick ui.Presence
		want      []string
	}{
		{"resumed", true, ui.PresenceOnline, ui.PresenceAway, []string{"online", "away"}},
		{"resumed, unchanged", true, ui.PresenceDND, ui.PresenceDND, []string{"dnd"}},
		{"resumed, now visible", true, ui.PresenceInvisible, ui.PresenceOnline, []string{"invisible", "visible", "online"}},
		{"resumed, now invisible", true, ui.PresenceOnline, ui.PresenceInvisible, []string{"online", "invisible"}},
		{"new stream", false, ui.PresenceOnline, ui.PresenceAway, []string{"online", "away"}},
		{"new stream, unchanged", false, ui.PresenceDND, ui.PresenceDND, []string{"dnd", "dnd"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := newOnlineAccount(t)
			o.srv.managed = tc.managed
			s := o.startAs(t, tc.had)
			o.loseConnection(t, s)
			o.choose(t, tc.pick)
			o.awaitOnline(t)
			o.handlesEvents(t, "back")
			if got := s.client.Load().Resumed(); got != tc.managed {
				t.Fatalf("resumed: %v, want %v", got, tc.managed)
			}
			o.told(t, tc.want...)
		})
	}
}

// TestStatusChosenWhileReconnectingReachesRooms: a room, which has its own
// presence of ours (XEP-0045 §7.7), hears it too.
func TestStatusChosenWhileReconnectingReachesRooms(t *testing.T) {
	const room = "tea@rooms." + fakeDomain
	o := newOnlineAccount(t)
	o.srv.managed = true
	s := o.startAs(t, ui.PresenceOnline)
	s.putRoom(room, "", "me", "", false)
	s.updateRoom(room, func(st *roomState) { st.joined = true })
	// Set rather than chosen, which could still be told on the lost stream.
	status := ui.PresenceXA
	s.own.chosen.Store(&status)
	o.srv.drop()
	o.awaitOnline(t)
	o.handlesEvents(t, "back")
	o.told(t, "online", "xa", room+"/me xa")
}

// TestStatusChosenOnline: each status chosen is told once, and one the
// server refuses doesn't keep the next from it.
func TestStatusChosenOnline(t *testing.T) {
	o := newOnlineAccount(t)
	o.srv.answer = func(iq fakeStanza) (string, bool) {
		return iq.fail("not-allowed"), strings.HasPrefix(iq.Inner, "<invisible ")
	}
	o.startAs(t, ui.PresenceInvisible)
	if err := o.a.SetAccountStatus(0, ui.PresenceInvisible); err == nil {
		t.Error("a refused status is taken for set")
	}
	o.choose(t, ui.PresenceDND)
	o.choose(t, ui.PresenceDND)
	o.choose(t, ui.PresenceChat)
	o.told(t, "invisible", "invisible", "dnd", "chat")
}

// TestOwnPhotoKeepsStatus: our presence sent again with our photo's hash
// says the status it did, and isn't sent while invisible.
func TestOwnPhotoKeepsStatus(t *testing.T) {
	for status, want := range map[ui.Presence][]string{
		ui.PresenceAway:      {"away", "away"},
		ui.PresenceInvisible: {"invisible"},
	} {
		t.Run(presenceNames[status], func(t *testing.T) {
			o := newOnlineAccount(t)
			asked := make(chan struct{}, 1)
			o.srv.answer = func(iq fakeStanza) (string, bool) {
				if iq.To != "" || !strings.Contains(iq.Inner, "vcard-temp") {
					return "", false
				}
				defer func() { asked <- struct{}{} }()
				return iq.result(`<vCard xmlns='vcard-temp'><PHOTO><BINVAL>cGhvdG8=</BINVAL></PHOTO></vCard>`), true
			}
			s := o.startAs(t, status)
			<-asked
			if status != ui.PresenceInvisible {
				eventually(t, comeOnlineWait, "presence is sent with the photo", func() bool { return len(o.srv.toldStatuses()) == len(want) })
			}
			if changed, err := s.client.Load().RefreshOwnPhoto(context.Background()); err != nil || changed {
				t.Errorf("the photo isn't known: changed %v, %v", changed, err)
			}
			o.told(t, want...)
		})
	}
}

// TestStatusWhileListed: a status chosen, with its account being listed and
// its connection coming back, is the one listed and told at the end.
func TestStatusWhileListed(t *testing.T) {
	o := newOnlineAccount(t)
	o.srv.managed = true
	s := o.startAs(t, ui.PresenceOnline)
	o.a.cfgAccounts = []config.Account{o.account}
	o.a.queries = o.db
	d := &daemonServer{a: o.a}

	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			default:
				d.listAccounts()
			}
		}
	}()
	for i := range 10 {
		if i == 5 {
			o.srv.drop()
		}
		o.choose(t, ui.PresenceAway)
		o.choose(t, ui.PresenceDND)
	}
	close(stop)
	<-stopped
	o.awaitOnline(t)
	eventually(t, comeOnlineWait, "dnd is told last", func() bool {
		got := o.srv.toldStatuses()
		return got[len(got)-1] == "dnd"
	})
	eventually(t, comeOnlineWait, "it's listed as online", func() bool { _, err := s.liveClient(); return err == nil })
	if got := d.listAccounts()[0].Status; got != ui.PresenceDND {
		t.Errorf("listed as %s, want dnd", presenceNames[got])
	}
}
