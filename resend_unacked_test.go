package main

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/xmpp"
)

type fakeResender struct {
	unacked []xmpp.UnackedMessage
	resent  []string
}

func (f *fakeResender) Unacked() []xmpp.UnackedMessage { return f.unacked }
func (f *fakeResender) Resend(m xmpp.UnackedMessage) error {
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
	client := &fakeResender{unacked: []xmpp.UnackedMessage{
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

// TestTrackResent: our messages that resuming the broken stream sent again
// are cleared of having failed (an ack ping given up on while the stream
// was down) and await the server's ack again; one already acknowledged
// isn't touched.
func TestTrackResent(t *testing.T) {
	ctx := context.Background()
	_, q, err := storage.Open(filepath.Join(t.TempDir(), "resent.db"))
	if err != nil {
		t.Fatal(err)
	}
	const me = "alice@localhost"
	for _, id := range []string{"lost", "acked"} {
		if _, err := q.InsertMessage(ctx, storage.InsertMessageParams{
			AccountJid: me, Sent: true, ToAttr: nullString("bob@localhost"), IDAttr: nullString(id),
			StanzaType: "chat", RosterJid: nullString("bob@localhost"),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := q.MarkMessageServerAcked(ctx, storage.MarkMessageServerAckedParams{
		AccountJid: me, IDAttr: nullString("acked"), RosterJid: nullString("bob@localhost"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := q.MarkMessageSendFailed(ctx, storage.MarkMessageSendFailedParams{
		AccountJid: me, IDAttr: nullString("lost"), RosterJid: nullString("bob@localhost"),
	}); err != nil {
		t.Fatal(err)
	}

	s := &accountSession{account: config.Account{JID: me}, db: q}
	a := &adapter{sessions: []*accountSession{s}}
	s.trackResent(ctx, a, []xmpp.UnackedMessage{
		{To: "bob@localhost/phone", ID: "lost", Type: "chat"},
		{To: "bob@localhost", ID: "acked", Type: "chat"},
	})
	s.ackMu.Lock()
	if s.ackTimer != nil {
		s.ackTimer.Stop()
	}
	pending := s.ackPending
	s.ackMu.Unlock()

	if want := []pendingAck{{to: "bob@localhost", id: "lost"}}; !slices.Equal(pending, want) {
		t.Errorf("awaiting ack %+v, want %+v", pending, want)
	}
	rows, err := q.ListMessagesByRoster(ctx, storage.ListMessagesByRosterParams{AccountJid: me, RosterJid: nullString("bob@localhost")})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Sendfailed {
			t.Errorf("%s still marked failed", r.Idattr.String)
		}
	}
}
