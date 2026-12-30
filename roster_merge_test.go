package main

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
)

const newcomer = "erin@" + fakeDomain

// versionedRoster has the server answer with the roster items it returns, set
// anew to change them, under a version.
func (o *onlineAccount) versionedRoster(items string) (set func(items string)) {
	var roster atomic.Value
	roster.Store(items)
	inner := o.srv.answer
	o.srv.answer = func(iq fakeStanza) (string, bool) {
		if strings.Contains(iq.Inner, "jabber:iq:roster") {
			return iq.result(`<query xmlns='jabber:iq:roster' ver='7'>` + roster.Load().(string) + `</query>`), true
		}
		if inner == nil {
			return "", false
		}
		return inner(iq)
	}
	return func(items string) { roster.Store(items) }
}

const (
	rosterBefore = `<item jid='` + carol + `' name='Carol' subscription='both'/><item jid='` + dave + `' subscription='both'/>`
	// Carol renamed, dave removed, erin asked for, and a room of ours on it.
	rosterAfter = `<item jid='` + teaRoom + `' subscription='none'/><item jid='` + carol + `' name='Caroline' subscription='both'/>` +
		`<item jid='` + newcomer + `' subscription='none' ask='subscribe'/>`
)

// storeBefore stores the account as an earlier run with rosterBefore left
// it, in teaRoom and with a message from dave unread.
func (o *onlineAccount) storeBefore(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	for jid, name := range map[string]string{carol: "Carol", dave: ""} {
		if err := o.db.UpsertRoster(ctx, storage.UpsertRosterParams{AccountJid: fakeUser, Jid: jid, Name: name, Subs: "both"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := o.db.BumpChatUnread(ctx, storage.BumpChatUnreadParams{AccountJid: fakeUser, RosterJid: dave, Delta: 1}); err != nil {
		t.Fatal(err)
	}
	o.putRoom(teaRoom, "", "me", "", false)
	o.persistRoom(ctx, teaRoom)
}

// wantStoredAfter checks what's stored is rosterAfter.
func (o *onlineAccount) wantStoredAfter(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	rows, err := o.db.ListRoster(ctx, fakeUser)
	if err != nil {
		t.Fatal(err)
	}
	var stored []string
	for _, r := range rows {
		stored = append(stored, r.Jid+" "+r.Name)
	}
	slices.Sort(stored)
	if want := []string{carol + " Caroline", newcomer + " ", teaRoom + " "}; !slices.Equal(stored, want) {
		t.Errorf("stored %q, want %q", stored, want)
	}
	if n, err := o.db.GetChatUnread(ctx, storage.GetChatUnreadParams{AccountJid: fakeUser, RosterJid: dave}); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("dave's unread count is still there: %d, %v", n, err)
	}
}

// TestRosterChangedMeanwhile: what was done to the contacts elsewhere while
// the account was offline is told to the TUIs, however it comes back.
func TestRosterChangedMeanwhile(t *testing.T) {
	for name, comeBack := range map[string]func(t *testing.T, o *onlineAccount, change func()){
		"at startup": func(t *testing.T, o *onlineAccount, change func()) {
			change()
			o.startAs(t, ui.PresenceOnline)
		},
		"from offline": func(t *testing.T, o *onlineAccount, change func()) {
			change()
			o.account.Status = presenceNames[ui.PresenceOffline]
			o.start(t)
			eventually(t, comeOnlineWait, "it's loaded", func() bool { s, err := o.a.session(0); return err == nil && s != nil })
			o.choose(t, ui.PresenceOnline)
		},
		"on a new stream": func(t *testing.T, o *onlineAccount, change func()) {
			s := o.startAs(t, ui.PresenceOnline)
			change()
			o.loseConnection(t, s)
		},
	} {
		t.Run(name, func(t *testing.T) {
			o := newOnlineAccount(t)
			o.storeBefore(t)
			setRoster := o.versionedRoster(rosterBefore)
			tuis, events := attachedClient(t)
			o.a.srv = tuis
			comeBack(t, o, func() { setRoster(rosterAfter) })

			var removed, renamed, added bool
			see := func(chat ui.Chat) {
				switch chat.Address {
				case carol:
					renamed = renamed || chat.Name == "Caroline"
				case newcomer:
					added = true
					if !chat.SubscriptionPending {
						t.Error("erin isn't shown as asked for")
					}
				case teaRoom:
					if !chat.Room {
						t.Error("the room is told of as a contact")
					}
				}
			}
			timeout := time.After(comeOnlineWait)
			for !removed || !renamed || !added {
				select {
				case ev := <-events:
					switch ev := ev.(type) {
					case ui.ChatRemovedMsg:
						removed = removed || ev.Address == dave
					case ui.ChatAddedMsg:
						see(ev.Chat)
					case ui.AccountLiveMsg:
						for _, chat := range ev.NewChats {
							see(chat)
						}
					case ui.AccountStatusChangedMsg:
						for _, chat := range ev.NewChats {
							see(chat)
						}
					}
				case <-timeout:
					t.Fatalf("told of dave removed: %v, carol renamed: %v, erin added: %v", removed, renamed, added)
				}
			}
			o.wantStoredAfter(t)
		})
	}
}

// TestEmptyRoster: a roster with no contacts left on it removes ours, and an
// answer without a roster, which says nothing changed, removes none.
func TestEmptyRoster(t *testing.T) {
	for name, tc := range map[string]struct {
		answer  string
		removed bool
	}{
		"empty":        {`<query xmlns='jabber:iq:roster' ver='8'/>`, true},
		"no roster":    {"", false},
		"another type": {`<query xmlns='jabber:iq:private'/>`, false},
	} {
		t.Run(name, func(t *testing.T) {
			o := newOnlineAccount(t)
			o.storeBefore(t)
			o.srv.answer = func(iq fakeStanza) (string, bool) {
				return iq.result(tc.answer), strings.Contains(iq.Inner, "jabber:iq:roster")
			}
			tuis, events := attachedClient(t)
			o.a.srv = tuis
			o.start(t) // startAs has carol write, which makes her a chat again

			var removed []string
			timeout := time.After(comeOnlineWait)
			for live := false; !live; {
				select {
				case ev := <-events:
					if gone, ok := ev.(ui.ChatRemovedMsg); ok {
						removed = append(removed, gone.Address)
					}
					_, live = ev.(ui.AccountLiveMsg) // the last to be told
				case <-timeout:
					t.Fatal("never told it's online")
				}
			}
			want, left := []string(nil), 2
			if tc.removed {
				want, left = []string{carol, dave}, 0
			}
			if !slices.Equal(removed, want) {
				t.Errorf("told %q are removed, want %q", removed, want)
			}
			rows, err := o.db.ListRoster(context.Background(), fakeUser)
			if err != nil || len(rows) != left {
				t.Errorf("%d contacts are stored, %v, want %d", len(rows), err, left)
			}
		})
	}
}

// TestAddedAgainAsTheRosterIs: an account added again has the contacts it has
// now, not those stored when it was removed.
func TestAddedAgainAsTheRosterIs(t *testing.T) {
	o := newOnlineAccount(t)
	o.storeBefore(t)
	o.versionedRoster(rosterAfter)
	s, got, err := connectAccount(context.Background(), &adapter{queries: o.db}, config.Account{JID: fakeUser, Password: "pw"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		s.wantOffline()
		o.srv.drop()
		s.client.Load().Close()
	})
	var contacts []string
	for _, chat := range got.Chats {
		if !chat.Room {
			contacts = append(contacts, chat.Address+" "+chat.Name)
		}
	}
	slices.Sort(contacts)
	if want := []string{carol + " Caroline", newcomer + " " + newcomer}; !slices.Equal(contacts, want) {
		t.Errorf("contacts %q, want %q", contacts, want)
	}
	if got.Connecting || got.Status != ui.PresenceOnline {
		t.Errorf("connecting: %v, status %q, want it online", got.Connecting, presenceNames[got.Status])
	}
	o.wantStoredAfter(t)
}

// TestRosterVersionOnceApplied: a roster fetched by a connection given up
// before applying it is fetched again, not taken for what we have.
func TestRosterVersionOnceApplied(t *testing.T) {
	o := newOnlineAccount(t)
	o.storeBefore(t)
	o.refuseInvisible(t, func() {})
	o.versionedRoster(rosterAfter)
	o.account.Status = presenceNames[ui.PresenceOffline]
	o.start(t)
	eventually(t, comeOnlineWait, "it's loaded", func() bool { s, err := o.a.session(0); return err == nil && s != nil })
	version := func() string {
		ver, err := o.db.GetRosterVersion(context.Background(), fakeUser)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			t.Fatal(err)
		}
		return ver
	}

	if err := o.a.SetAccountStatus(0, ui.PresenceInvisible); !errors.Is(err, errCantHide) {
		t.Fatalf("going invisible: %v, want it refused", err)
	}
	if got := version(); got != "" {
		t.Errorf("version %q is stored, its roster never applied", got)
	}
	o.choose(t, ui.PresenceOnline)
	if got := version(); got != "7" {
		t.Errorf("version %q is stored, want 7", got)
	}
	o.wantStoredAfter(t)
}
