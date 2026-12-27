package main

import (
	"context"
	"crypto/tls"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
)

// uploads is an upload service (XEP-0363) that holds each file until let.
type uploads struct {
	asked chan struct{} // one for each file it's asked to take
	let   chan struct{} // closed, or one for each it may answer
}

func (o *onlineAccount) takesUploads(t *testing.T) *uploads {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	u := &uploads{asked: make(chan struct{}, 100), let: make(chan struct{})}
	files := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
	}))
	files.TLS = &tls.Config{Certificates: []tls.Certificate{fakeCert}}
	files.StartTLS()
	t.Cleanup(files.Close)
	_, port, _ := strings.Cut(files.Listener.Addr().String(), ":")
	url := "https://" + fakeDomain + ":" + port + "/photo.png"

	o.srv.answer = func(iq fakeStanza) (string, bool) {
		switch {
		case strings.Contains(iq.Inner, "disco#items") && iq.To == fakeDomain:
			return iq.result(`<query xmlns='http://jabber.org/protocol/disco#items'><item jid='upload.` + fakeDomain + `'/></query>`), true
		case strings.Contains(iq.Inner, "disco#info") && iq.To == "upload."+fakeDomain:
			return iq.result(`<query xmlns='http://jabber.org/protocol/disco#info'><identity category='store' type='file'/><feature var='urn:xmpp:http:upload:0'/></query>`), true
		case strings.Contains(iq.Inner, "urn:xmpp:http:upload:0"):
			u.asked <- struct{}{}
			<-u.let
			return iq.result(`<slot xmlns='urn:xmpp:http:upload:0'><put url='` + url + `'/><get url='` + url + `'/></slot>`), true
		}
		return "", false
	}
	return u
}

func (u *uploads) await(t *testing.T) {
	t.Helper()
	select {
	case <-u.asked:
	case <-time.After(comeOnlineWait):
		t.Fatal("the file isn't being uploaded")
	}
}

// sentBodies is the bodies of the next n messages sent to a contact.
func (o *onlineAccount) sentBodies(t *testing.T, to string, n int) []string {
	t.Helper()
	var bodies []string
	timeout := time.After(comeOnlineWait)
	for len(bodies) < n {
		select {
		case m := <-o.srv.messages:
			if _, body, ok := strings.Cut(m.Inner, "<body>"); ok && bareJID(m.To) == to {
				body, _, _ = strings.Cut(body, "</body>")
				bodies = append(bodies, body)
			}
		case <-timeout:
			t.Fatalf("sent to %s: %q, want %d messages", to, bodies, n)
		}
	}
	return bodies
}

func photo(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "photo.png")
	if err := os.WriteFile(path, []byte("photo"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestSendsKeepTheirOrder: what's sent to a chat with others still queued
// goes after them, though we're online, the connection being lost midway
// and all; an edit of a message, after an earlier edit of it.
func TestSendsKeepTheirOrder(t *testing.T) {
	o := newOnlineAccount(t)
	u := o.takesUploads(t)
	o.queue(t, carol, "", photo(t))
	o.queue(t, carol, "one", "")
	if err := o.enqueueOutbox(context.Background(), carol, "edited once", ui.SendOptions{ReplaceID: "m1"}); err != nil {
		t.Fatal(err)
	}
	o.start(t)
	o.awaitOnline(t)
	u.await(t)
	if _, err := o.a.Send(0, carol, "two", ui.SendOptions{LocalID: "two"}); !errors.Is(err, ui.ErrQueued) {
		t.Fatalf("sent with others queued: %v, want it queued", err)
	}
	if _, err := o.a.Send(0, carol, "edited twice", ui.SendOptions{ReplaceID: "m1"}); !errors.Is(err, ui.ErrQueued) {
		t.Fatalf("edited with others queued: %v, want it queued", err)
	}
	if _, err := o.a.Send(0, dave, "elsewhere", ui.SendOptions{LocalID: "three"}); err != nil {
		t.Errorf("another chat's waits too: %v", err)
	}

	o.srv.drop()
	o.awaitOnline(t)
	u.await(t) // from the start: it hadn't got its place yet
	close(u.let)

	got := o.sentBodies(t, carol, 5)
	if !strings.HasSuffix(got[0], "/photo.png") || !slices.Equal(got[1:], []string{"one", "edited once", "two", "edited twice"}) {
		t.Errorf("sent in the order %q", got)
	}
	eventually(t, comeOnlineWait, "the queue is empty", func() bool {
		rows, err := o.db.ListOutboxByAccount(context.Background(), fakeUser)
		return err == nil && len(rows) == 0
	})
	if _, err := o.a.Send(0, carol, "three", ui.SendOptions{LocalID: "four"}); err != nil {
		t.Errorf("sending with nothing queued: %v", err)
	}
}

// TestDeletedWhileFileUploads: what's deleted from the queue while a file in
// front of it is uploaded, and that file itself, isn't sent.
func TestDeletedWhileFileUploads(t *testing.T) {
	o := newOnlineAccount(t)
	u := o.takesUploads(t)
	o.queue(t, carol, "", photo(t))
	o.queue(t, carol, "regretted", "")
	o.queue(t, carol, "kept", "")
	o.start(t)
	o.awaitOnline(t)
	u.await(t)
	for _, body := range []string{"", "regretted"} {
		if err := o.a.DeleteQueued(0, "local "+body); err != nil {
			t.Fatal(err)
		}
	}
	close(u.let)
	if got := o.sentBodies(t, carol, 1); got[0] != "kept" {
		t.Errorf("sent %q, deleted before", got[0])
	}
}

// TestTooLateToDelete: a queued message on its way out can't be deleted, and
// can again should it have to wait after all.
func TestTooLateToDelete(t *testing.T) {
	s := newTestAccountSession(t)
	a := &adapter{sessions: []*accountSession{s}}
	ctx := context.Background()
	if err := s.enqueueOutbox(ctx, carol, "hi", ui.SendOptions{LocalID: "l1"}); err != nil {
		t.Fatal(err)
	}
	row, _ := s.nextQueued(ctx, carol, 0)
	release, ok := s.claimQueued(ctx, s.openQueued(row))
	if !ok {
		t.Fatal("not there to send")
	}
	if err := a.DeleteQueued(0, "l1"); err == nil {
		t.Error("deleted while being sent")
	}
	if _, ok := s.nextQueued(ctx, carol, 0); !ok {
		t.Error("refused, but gone from the queue")
	}
	release()
	if err := a.DeleteQueued(0, "l1"); err != nil {
		t.Error(err)
	}
	if _, ok := s.claimQueued(ctx, s.openQueued(row)); ok {
		t.Error("deleted, but still to be sent")
	}
}

// TestFailedUploadCanBeRetried: a queued file the server won't take is kept
// as failed with its path, also after a restart; retried, it's there once.
func TestFailedUploadCanBeRetried(t *testing.T) {
	o := newOnlineAccount(t)
	path := photo(t)
	o.queue(t, carol, "", path) // no upload service
	o.start(t)
	shown := func() []ui.Message {
		byPeer, err := pendingOutboxMessagesByPeer(context.Background(), o.db, o.account, nil)
		if err != nil {
			t.Fatal(err)
		}
		return byPeer[carol]
	}
	eventually(t, comeOnlineWait, "it's shown as failed", func() bool { msgs := shown(); return len(msgs) == 1 && msgs[0].Failed })
	if m := shown()[0]; !slices.Equal(m.PendingAttachmentPaths, []string{path}) || !strings.HasPrefix(m.Content, "[failed: ") {
		t.Errorf("failed, it shows as %q with the files %q", m.Content, m.PendingAttachmentPaths)
	}
	o.queue(t, carol, "", path)
	if msgs := shown(); len(msgs) != 1 {
		t.Errorf("%d messages once queued again, want 1", len(msgs))
	}
}

// TestQueuedRetryReplacesFailedMessage: a failed message retried while
// offline is there once, as the queued one.
func TestQueuedRetryReplacesFailedMessage(t *testing.T) {
	s := newTestAccountSession(t)
	a := &adapter{sessions: []*accountSession{s}}
	ctx := context.Background()
	if _, err := s.db.InsertMessage(ctx, storage.InsertMessageParams{
		AccountJid: s.account.JID, Sent: true, ToAttr: nullString(carol), IDAttr: nullString("lost"),
		StanzaType: "chat", RosterJid: nullString(carol),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Send(0, carol, "hi", ui.SendOptions{LocalID: "l1", SupersedesID: "lost"}); !errors.Is(err, ui.ErrQueued) {
		t.Fatal(err)
	}
	if rows, err := s.db.ListMessagesByRoster(ctx, storage.ListMessagesByRosterParams{AccountJid: s.account.JID, RosterJid: nullString(carol)}); err != nil || len(rows) != 0 {
		t.Errorf("the failed message is still there beside the queued one: %d, %v", len(rows), err)
	}
}

// TestLaterUnackedChangeWins: of two edits of a message the server never
// acknowledged, only the later is sent again.
func TestLaterUnackedChangeWins(t *testing.T) {
	s := newTestAccountSession(t)
	a := &adapter{sessions: []*accountSession{s}}
	ctx := context.Background()
	const room = "room@muc.kage.test"
	client := &fakeResender{}
	edit := func(to, typ, id, body, target string) {
		s.keepSentChange(id, sentChange{to: to, body: body, opts: ui.SendOptions{ReplaceID: target}})
		client.unacked = append(client.unacked, xmpp.SentMessage{To: to, ID: id, Type: typ})
	}
	edit(room, "groupchat", "r1", "older", "m1")
	edit(room, "groupchat", "r2", "another", "m2")
	edit(room, "groupchat", "r3", "newer", "m1")
	edit(carol, "chat", "c1", "older", "m1")
	edit(carol, "chat", "c2", "newer", "m1")
	s.resendUnacked(ctx, a, client)

	var queued []string
	rows, err := s.loadOutbox(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range rows {
		queued = append(queued, q.body)
	}
	if !slices.Equal(queued, []string{"another", "newer"}) {
		t.Errorf("queued for the room: %q", queued)
	}
	if !slices.Equal(client.resent, []string{"c2"}) {
		t.Errorf("sent to the contact again: %q", client.resent)
	}
}
