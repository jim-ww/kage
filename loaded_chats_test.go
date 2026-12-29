package main

import (
	"context"
	"testing"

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
		chats, messages, _, err := connectAccountLive(context.Background(), want, o.a, s)
		if err != nil {
			t.Fatal(err)
		}
		online(t, o, s)
		wantHistory(t, chats, messages, map[string]string{carol: "to carol"})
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
