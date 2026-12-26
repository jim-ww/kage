package main

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
)

type fakeResender struct {
	unacked []xmpp.SentMessage
	resent  []string
}

func (f *fakeResender) Unacked() []xmpp.SentMessage { return f.unacked }
func (f *fakeResender) Resend(m xmpp.SentMessage) error {
	f.resent = append(f.resent, m.ID)
	return nil
}

// TestResendUnacked: of what a broken stream's server never acknowledged,
// our stored messages to a contact are sent again, cleared of having
// failed; one to a room, not rejoined yet, is marked failed; one already
// acknowledged, or not stored (a chat state), isn't touched.
func TestResendUnacked(t *testing.T) {
	ctx := context.Background()
	_, q, err := storage.Open(filepath.Join(t.TempDir(), "resend.db"))
	if err != nil {
		t.Fatal(err)
	}
	const me = "alice@localhost"
	store := func(to, id, typ string) {
		t.Helper()
		if _, err := q.InsertMessage(ctx, storage.InsertMessageParams{
			AccountJid: me, Sent: true, ToAttr: nullString(to), IDAttr: nullString(id),
			StanzaType: typ, RosterJid: nullString(to),
		}); err != nil {
			t.Fatal(err)
		}
	}
	store("bob@localhost", "lost", "chat")
	store("bob@localhost", "acked", "chat")
	store("room@muc.localhost", "inroom", "groupchat")
	if _, err := q.MarkMessageSendFailed(ctx, storage.MarkMessageSendFailedParams{
		AccountJid: me, IDAttr: nullString("lost"), RosterJid: nullString("bob@localhost"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := q.MarkMessageServerAcked(ctx, storage.MarkMessageServerAckedParams{
		AccountJid: me, IDAttr: nullString("acked"), RosterJid: nullString("bob@localhost"),
	}); err != nil {
		t.Fatal(err)
	}

	s := &accountSession{account: config.Account{JID: me}, db: q}
	a := &adapter{sessions: []*accountSession{s}}
	client := &fakeResender{unacked: []xmpp.SentMessage{
		{To: "bob@localhost/phone", ID: "lost", Type: "chat"},
		{To: "bob@localhost", ID: "acked", Type: "chat"},
		{To: "bob@localhost", ID: "typing", Type: "chat"},
		{To: "room@muc.localhost", ID: "inroom", Type: "groupchat"},
	}}
	s.resendUnacked(ctx, a, client)
	s.ackMu.Lock()
	if s.ackTimer != nil {
		s.ackTimer.Stop()
	}
	s.ackMu.Unlock()

	if !slices.Equal(client.resent, []string{"lost"}) {
		t.Errorf("resent %q, want [lost]", client.resent)
	}
	failed := func(to, id string) bool {
		t.Helper()
		rows, err := q.ListMessagesByRoster(ctx, storage.ListMessagesByRosterParams{AccountJid: me, RosterJid: nullString(to)})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if r.Idattr.String == id {
				return r.Sendfailed
			}
		}
		t.Fatalf("no message %s", id)
		return false
	}
	if failed("bob@localhost", "lost") {
		t.Error("the resent message is still marked failed")
	}
	if !failed("room@muc.localhost", "inroom") {
		t.Error("the room message isn't marked failed")
	}
	if failed("bob@localhost", "acked") {
		t.Error("an acknowledged message was marked failed")
	}
}

// TestResendUnackedChanges: an edit, reaction or retraction the server never
// acknowledged is sent again as it was to a contact, and queued for a room,
// unless a later one is queued already or the message it changes was lost
// too; one acknowledged is forgotten.
func TestResendUnackedChanges(t *testing.T) {
	ctx := context.Background()
	_, q, err := storage.Open(filepath.Join(t.TempDir(), "changes.db"))
	if err != nil {
		t.Fatal(err)
	}
	const bob, room = "bob@localhost", "room@muc.localhost"
	s := &accountSession{account: config.Account{JID: "alice@localhost"}, db: q}
	a := &adapter{sessions: []*accountSession{s}}
	s.keepSentChange("edit", sentChange{to: bob, body: "new", opts: ui.SendOptions{ReplaceID: "m1"}})
	s.keepSentChange("roomedit", sentChange{to: room, body: "new", opts: ui.SendOptions{ReplaceID: "m2"}})
	s.keepSentChange("old", sentChange{to: room, opts: ui.SendOptions{ReactionTargetID: "m2", Reactions: []string{"👍"}}})
	s.keepSentChange("oflost", sentChange{to: room, body: "new", opts: ui.SendOptions{ReplaceID: "inroom"}})
	s.keepSentChange("handled", sentChange{to: bob, opts: ui.SendOptions{RetractID: "m1"}})
	s.markHandled(ctx, nil, 0, []xmpp.SentMessage{{To: bob, ID: "handled", Type: "chat"}})
	if err := s.enqueueOutbox(ctx, room, "", ui.SendOptions{ReactionTargetID: "m2", Reactions: []string{"🔥"}}); err != nil {
		t.Fatal(err)
	}

	client := &fakeResender{unacked: []xmpp.SentMessage{
		{To: bob, ID: "edit", Type: "chat"},
		{To: room, ID: "roomedit", Type: "groupchat"},
		{To: room, ID: "old", Type: "groupchat"},
		{To: room, ID: "inroom", Type: "groupchat"},
		{To: room, ID: "oflost", Type: "groupchat"},
		{To: bob, ID: "handled", Type: "chat"},
	}}
	s.resendUnacked(ctx, a, client)

	if !slices.Equal(client.resent, []string{"edit"}) {
		t.Errorf("resent %q, want [edit]", client.resent)
	}
	if _, ok := s.sentChange("edit"); !ok {
		t.Error("the resent edit was forgotten before it was acknowledged")
	}
	queued, err := s.loadOutbox(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(queued) != 2 || !slices.Equal(queued[0].opts.Reactions, []string{"🔥"}) || queued[1].opts.ReplaceID != "m2" || queued[1].body != "new" {
		t.Errorf("queued %+v, want the later reaction, then the room's edit", queued)
	}
}

// TestMarkHandled: what the server acknowledges handling (XEP-0198 §4) is
// marked ServerAcked under the chat it's stored in, a message to a full JID
// under the contact's bare one; what isn't stored (a chat state) is passed
// over.
func TestMarkHandled(t *testing.T) {
	ctx := context.Background()
	_, q, err := storage.Open(filepath.Join(t.TempDir(), "handled.db"))
	if err != nil {
		t.Fatal(err)
	}
	const me = "alice@localhost"
	if _, err := q.InsertMessage(ctx, storage.InsertMessageParams{
		AccountJid: me, Sent: true, ToAttr: nullString("bob@localhost"), IDAttr: nullString("m1"),
		StanzaType: "chat", RosterJid: nullString("bob@localhost"),
	}); err != nil {
		t.Fatal(err)
	}

	s := &accountSession{account: config.Account{JID: me}, db: q}
	s.markHandled(ctx, nil, 0, []xmpp.SentMessage{
		{To: "bob@localhost/phone", ID: "m1", Type: "chat"},
		{To: "bob@localhost", ID: "typing", Type: "chat"},
	})
	acked, err := messageAcked(ctx, q, me, "bob@localhost", "m1")
	if err != nil {
		t.Fatal(err)
	}
	if !acked {
		t.Error("the handled message isn't marked ServerAcked")
	}
}

func messageAcked(ctx context.Context, q *storage.Queries, accountJID, rosterJID, id string) (bool, error) {
	rows, err := q.ListMessagesByRoster(ctx, storage.ListMessagesByRosterParams{AccountJid: accountJID, RosterJid: nullString(rosterJID)})
	if err != nil {
		return false, err
	}
	for _, r := range rows {
		if r.Idattr.String == id {
			return r.Serveracked, nil
		}
	}
	return false, nil
}
