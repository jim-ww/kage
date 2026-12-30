package main

import (
	"context"
	"testing"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
)

// storeKnown has the account know dave from an earlier run, and hold a
// message each with dave and carol, who is not on its stored roster.
func (o *onlineAccount) storeKnown(t *testing.T) {
	t.Helper()
	if err := o.db.UpsertRoster(context.Background(), storage.UpsertRosterParams{AccountJid: fakeUser, Jid: dave, Subs: "both"}); err != nil {
		t.Fatal(err)
	}
	o.storeSent(t, dave, "to dave")
	o.storeSent(t, carol, "to carol")
}

// storeSent stores a message sent to peer in an earlier run, its ID its text.
func (o *onlineAccount) storeSent(t *testing.T, peer, text string) {
	t.Helper()
	if _, err := o.db.InsertMessage(context.Background(), storage.InsertMessageParams{
		AccountJid: fakeUser, Sent: true, ToAttr: nullString(peer), IDAttr: nullString(text),
		Body: nullString(text), StanzaType: "chat", RosterJid: nullString(peer),
	}); err != nil {
		t.Fatal(err)
	}
}

func wantHistory(t *testing.T, chats []ui.Chat, messages map[int][]ui.Message, want map[string]string) {
	t.Helper()
	if len(chats) != len(want) || len(messages) != len(want) {
		t.Fatalf("%d chats with %d histories, want %d", len(chats), len(messages), len(want))
	}
	for i, chat := range chats {
		if msgs := messages[i]; len(msgs) != 1 || msgs[0].ID != want[chat.Address] {
			t.Errorf("%s's history is %+v, want %q", chat.Address, msgs, want[chat.Address])
		}
	}
}

// TestNewContactsToldThoughTakenOffline: taking the account offline as it
// connects doesn't lose the contacts it learned of, known from then on.
func TestNewContactsToldThoughTakenOffline(t *testing.T) {
	for name, connect := range map[string]func(*testing.T, *onlineAccount){
		"at startup": func(t *testing.T, o *onlineAccount) {
			o.account.Status = presenceNames[ui.PresenceInvisible]
			o.start(t)
		},
		"on a retry": func(t *testing.T, o *onlineAccount) {
			o.account.Status = presenceNames[ui.PresenceInvisible]
			o.srv.refuseNext(1)
			o.start(t)
		},
		"from offline": func(t *testing.T, o *onlineAccount) {
			o.account.Status = presenceNames[ui.PresenceOffline]
			o.start(t)
			eventually(t, comeOnlineWait, "it's loaded", func() bool { s, err := o.a.session(0); return err == nil && s != nil })
			o.choose(t, ui.PresenceInvisible)
		},
	} {
		t.Run(name, func(t *testing.T) {
			o := newOnlineAccount(t)
			o.storeKnown(t)
			tuis, events := attachedClient(t)
			o.a.srv = tuis
			// Asked for once the roster is fetched.
			o.refuseInvisible(t, func() {
				if err := o.a.SetAccountStatus(0, ui.PresenceOffline); err != nil {
					t.Error(err)
				}
			})
			connect(t, o)

			timeout := time.After(comeOnlineWait)
			for {
				var chats []ui.Chat
				messages := map[int][]ui.Message{}
				select {
				case ev := <-events:
					switch ev := ev.(type) {
					case ui.ChatAddedMsg:
						chats, messages[0] = []ui.Chat{ev.Chat}, ev.Messages
					case ui.AccountLiveMsg:
						chats, messages = ev.NewChats, ev.NewMessages
					}
				case <-timeout:
					t.Fatal("carol, new to the account, was never told of")
				}
				if len(chats) == 0 {
					continue
				}
				wantHistory(t, chats, messages, map[string]string{carol: "to carol"})
				if s, _ := o.a.session(0); s.status() != ui.PresenceOffline {
					t.Errorf("the status is %q, want offline", presenceNames[s.status()])
				}
				return
			}
		})
	}
}

// TestNewContactsHistory: a contact the stored roster didn't have comes with
// its own history, among the new ones as in a whole account.
func TestNewContactsHistory(t *testing.T) {
	acct := config.Account{JID: fakeUser, Password: "pw"}
	online := func(t *testing.T, o *onlineAccount, s *accountSession) {
		t.Cleanup(func() {
			s.wantOffline()
			o.srv.drop()
			s.client.Load().Close()
		})
	}

	t.Run("among the new", func(t *testing.T) {
		o := newOnlineAccount(t)
		o.storeKnown(t)
		s, _, err := connectAccountLocal(context.Background(), acct, o.db, nil)
		if err != nil {
			t.Fatal(err)
		}
		want, _ := s.wantOnline(context.Background())
		loaded, err := connectAccountLive(context.Background(), want, o.a, s)
		if err != nil {
			t.Fatal(err)
		}
		online(t, o, s)
		wantHistory(t, loaded.chats, loaded.messages, map[string]string{carol: "to carol"})
	})

	t.Run("in a whole account", func(t *testing.T) {
		o := newOnlineAccount(t)
		o.storeKnown(t)
		s, got, err := connectAccount(context.Background(), &adapter{queries: o.db}, acct)
		if err != nil {
			t.Fatal(err)
		}
		online(t, o, s)
		wantHistory(t, got.Chats, got.Messages, map[string]string{dave: "to dave", carol: "to carol"})
	})
}
