package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	omemolib "github.com/jim-ww/omemo-go"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
)

const (
	carol  = "carol@" + fakeDomain
	dave   = "dave@" + fakeDomain
	silent = "bob@silent.test" // a contact whose server never answers

	comeOnlineWait = 10 * time.Second
)

// onlineAccount is fakeUser's account on a fakeServer.
type onlineAccount struct {
	*accountSession // before it's connected, only for what's stored
	a               *adapter
	srv             *fakeServer
	db              *storage.Queries
}

func newOnlineAccount(t *testing.T) *onlineAccount {
	t.Helper()
	// Of its own: a status is saved there, and the daemon found by it told.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	srv := startFakeServer(t)
	srv.roster = `<item jid='` + carol + `' subscription='both'/><item jid='` + dave + `' subscription='both'/>`
	_, db, err := storage.Open(filepath.Join(t.TempDir(), "online.db"))
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	o := &onlineAccount{a: &adapter{sessions: make([]*accountSession, 1), cfgPath: cfgPath}, srv: srv, db: db}
	o.accountSession = &accountSession{account: config.Account{JID: fakeUser, Password: "pw"}, db: db}
	for _, to := range []string{carol, dave} {
		o.encrypt(t, to, "none")
	}
	return o
}

func (o *onlineAccount) encrypt(t *testing.T, to, mode string) {
	t.Helper()
	if err := o.db.SetChatEncryptionMode(context.Background(), storage.SetChatEncryptionModeParams{
		AccountJid: fakeUser, RosterJid: to, Mode: mode,
	}); err != nil {
		t.Fatal(err)
	}
}

// start connects the account as the daemon does at startup.
func (o *onlineAccount) start(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		connectAndSuperviseAccount(ctx, o.a.srv, o.a, 0, o.account, o.db, nil)
	}()
	t.Cleanup(func() {
		if s, _ := o.a.session(0); s != nil {
			s.wantOffline()
		}
		o.srv.drop()
		cancel()
		<-done
	})
}

func (o *onlineAccount) queue(t *testing.T, to, body, filePath string) {
	t.Helper()
	if err := o.enqueueOutboxRow(context.Background(), to, body, ui.SendOptions{LocalID: "local " + body}, filePath); err != nil {
		t.Fatal(err)
	}
}

func (o *onlineAccount) awaitOnline(t *testing.T) {
	t.Helper()
	eventually(t, comeOnlineWait, "it's online", o.srv.isOnline)
}

// awaitMessage is the next message sent to a contact that contains want.
func (o *onlineAccount) awaitMessage(t *testing.T, to, want string) {
	t.Helper()
	timeout := time.After(comeOnlineWait)
	for {
		select {
		case m := <-o.srv.messages:
			if bareJID(m.To) == to && strings.Contains(m.Inner, want) {
				return
			}
		case <-timeout:
			t.Fatalf("%q wasn't sent to %s", want, to)
		}
	}
}

// eventually polls cond until it holds or d passes.
func eventually(t *testing.T, d time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// handlesEvents checks a message that arrives is handled, not left waiting.
func (o *onlineAccount) handlesEvents(t *testing.T, id string) {
	t.Helper()
	o.srv.push(`<message from='` + carol + `/phone' to='` + fakeUser + `' type='chat' id='` + id + `'><body>hi</body></message>`)
	eventually(t, comeOnlineWait, "message "+id+" is stored", func() bool {
		_, err := o.db.GetMessageCursorByIDAttr(context.Background(), storage.GetMessageCursorByIDAttrParams{
			AccountJid: fakeUser, RosterJid: nullString(carol), IDAttr: nullString(id),
		})
		return err == nil
	})
}

// waysOnline are the ways a connection comes about, each from an account not
// connected yet to before what's queued is sent on it.
var waysOnline = map[string]func(t *testing.T, o *onlineAccount, before func()){
	"first connect": func(t *testing.T, o *onlineAccount, before func()) {
		before()
		o.start(t)
		o.awaitOnline(t)
	},
	"first connect, retried": func(t *testing.T, o *onlineAccount, before func()) {
		before()
		o.srv.refuseNext(1)
		o.start(t)
		o.awaitOnline(t)
	},
	"new stream": func(t *testing.T, o *onlineAccount, before func()) {
		o.start(t)
		o.awaitOnline(t)
		o.handlesEvents(t, "first")
		before()
		o.srv.drop()
		o.awaitOnline(t)
	},
	"resumed stream": func(t *testing.T, o *onlineAccount, before func()) {
		o.srv.managed = true
		o.start(t)
		o.awaitOnline(t)
		o.handlesEvents(t, "first")
		before()
		o.srv.drop()
		o.awaitOnline(t)
		eventually(t, comeOnlineWait, "the stream is resumed", func() bool {
			s, _ := o.a.session(0)
			client := s.client.Load()
			return client != nil && client.Resumed()
		})
	},
}

// TestOnlineDespiteSilentContact: a contact whose server never answers
// doesn't keep the account from handling what arrives, nor from having the
// other contacts' device lists.
func TestOnlineDespiteSilentContact(t *testing.T) {
	for way, comeOnline := range waysOnline {
		t.Run(way, func(t *testing.T) {
			o := newOnlineAccount(t)
			o.srv.roster += `<item jid='` + silent + `' subscription='both'/>`
			o.srv.answer = func(iq fakeStanza) (string, bool) { return "", iq.To == silent }
			comeOnline(t, o, func() {})
			o.handlesEvents(t, "second")

			s, _ := o.a.session(0)
			synced := func(peer string) bool {
				s.peerDeviceSyncMu.Lock()
				defer s.peerDeviceSyncMu.Unlock()
				_, ok := s.peerDeviceSyncedAt[peerDeviceSyncKey(omemolib.ProtocolV2, peer)]
				return ok
			}
			eventually(t, comeOnlineWait, "the others' device lists are fetched", func() bool { return synced(carol) && synced(dave) })
			if synced(silent) {
				t.Error("a device list never received counts as fetched")
			}
		})
	}
}

// TestOnlineDuringQueuedUpload: while a queued file is uploaded, what
// arrives is handled and what's queued for others is sent; what's queued
// after it for the same contact waits, and nothing goes twice.
func TestOnlineDuringQueuedUpload(t *testing.T) {
	for way, comeOnline := range waysOnline {
		t.Run(way, func(t *testing.T) {
			o := newOnlineAccount(t)
			file := filepath.Join(t.TempDir(), "photo.png")
			if err := os.WriteFile(file, []byte("photo"), 0o600); err != nil {
				t.Fatal(err)
			}
			asked, release := make(chan struct{}), make(chan struct{})
			var slots atomic.Int32
			o.srv.answer = func(iq fakeStanza) (string, bool) {
				switch {
				case strings.Contains(iq.Inner, "disco#items") && iq.To == fakeDomain:
					return iq.result(`<query xmlns='http://jabber.org/protocol/disco#items'><item jid='upload.` + fakeDomain + `'/></query>`), true
				case strings.Contains(iq.Inner, "disco#info") && iq.To == "upload."+fakeDomain:
					return iq.result(`<query xmlns='http://jabber.org/protocol/disco#info'><identity category='store' type='file'/><feature var='urn:xmpp:http:upload:0'/></query>`), true
				case strings.Contains(iq.Inner, "urn:xmpp:http:upload:0"):
					if slots.Add(1) == 1 {
						close(asked)
					}
					<-release
					return iq.fail("not-allowed"), true
				}
				return "", false
			}
			comeOnline(t, o, func() {
				o.queue(t, carol, "with a file", file)
				o.queue(t, carol, "after the file", "")
				o.queue(t, dave, "to someone else", "")
			})
			select {
			case <-asked:
			case <-time.After(comeOnlineWait):
				t.Fatal("the file isn't being uploaded")
			}
			o.awaitMessage(t, dave, "to someone else")
			o.handlesEvents(t, "second")

			// As a room letting us in does meanwhile.
			s, _ := o.a.session(0)
			again := make(chan struct{})
			go func() { defer close(again); s.flushQueued(context.Background()) }()
			if q, err := s.loadOutbox(context.Background()); err != nil || len(q) != 2 {
				t.Errorf("queued for %s during the upload: %d, %v, want both", carol, len(q), err)
			}
			close(release)
			o.awaitMessage(t, carol, "after the file")
			<-again
			if n := slots.Load(); n != 1 {
				t.Errorf("the file was uploaded %d times", n)
			}
			o.handlesEvents(t, "third")
			if q, err := s.loadOutbox(context.Background()); err != nil || len(q) != 0 {
				t.Errorf("still queued: %d, %v", len(q), err)
			}
		})
	}
}

// TestQueuedToSilentContactFails: a queued message that can't be encrypted,
// the contact's server never answering, is given up as failed, and is there
// to be retried after a restart.
func TestQueuedToSilentContactFails(t *testing.T) {
	refresh, whole := peerDeviceSyncTimeout, queuedSendTimeout
	peerDeviceSyncTimeout, queuedSendTimeout = 50*time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { peerDeviceSyncTimeout, queuedSendTimeout = refresh, whole })

	o := newOnlineAccount(t)
	o.srv.roster += `<item jid='` + silent + `' subscription='both'/>`
	o.srv.answer = func(iq fakeStanza) (string, bool) { return "", iq.To == silent }
	o.encrypt(t, silent, "omemo-v2")
	o.queue(t, silent, "anyone there", "")
	if err := o.enqueueOutbox(context.Background(), silent, "an edit, shown nowhere", ui.SendOptions{ReplaceID: "m1"}); err != nil {
		t.Fatal(err)
	}
	o.start(t)
	o.awaitOnline(t)

	eventually(t, comeOnlineWait, "it's stored as failed", func() bool {
		rows, err := o.db.ListOutboxByAccount(context.Background(), fakeUser)
		return err == nil && len(rows) == 1 && rows[0].Failed
	})
}
