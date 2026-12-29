//go:build integration

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
	omemolib "github.com/jim-ww/omemo-go"
)

// fileOfferTest is alice, a bare client, offering bob, a daemon's session,
// a file.
type fileOfferTest struct {
	t     *testing.T
	ctx   context.Context
	alice *xmpp.Client
	bob   *accountSession
	dir   string // bob's downloads
	data  []byte
	sid   string
}

func newFileOfferTest(t *testing.T) *fileOfferTest {
	dir := t.TempDir()
	t.Setenv("XDG_DOWNLOAD_DIR", dir)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	tlsConfig := devtestTLSConfig(t)
	aliceJID, alicePW := newThrowawayAccount(ctx, t, tlsConfig)
	bobJID, bobPW := newThrowawayAccount(ctx, t, tlsConfig)
	alice, err := xmpp.Dial(ctx, aliceJID, alicePW, tlsConfig)
	if err != nil {
		t.Fatalf("dial alice: %v", err)
	}
	t.Cleanup(func() { alice.Close() })
	bob := newCallTestSession(t, ctx, bobJID, bobPW)
	go listen(ctx, nil, 0, bob)
	data := make([]byte, 20*xmpp.IBBBlockSize+77)
	rand.Read(data)
	return &fileOfferTest{t: t, ctx: ctx, alice: alice, bob: bob, dir: dir, data: data, sid: newTransferSID()}
}

// offer sends bob the file over transport (IBB, or nil for another kind),
// with hash as its hash, and waits for bob to have it on offer.
func (f *fileOfferTest) offer(ibb *xmpp.IBBTransport, hash xmpp.Hash) *fileTransfer {
	f.t.Helper()
	ct := xmpp.JingleContent{
		Creator: "initiator", Name: "f", Senders: "initiator",
		FileTransfer: &xmpp.FileTransferDescription{File: xmpp.JingleFile{
			Name: "../secret/photo.bin", Size: int64(len(f.data)), Hashes: []xmpp.Hash{hash},
		}},
		IBB: ibb,
	}
	if ibb == nil {
		// Not one kage takes: an ICE-UDP transport stands in.
		ct.Transport = &xmpp.ICEUDPTransport{Ufrag: "u", Pwd: "p"}
	}
	if err := f.alice.SendSessionInitiate(f.ctx, f.bob.client.Load().FullJID(), xmpp.JingleIQ{SID: f.sid, Contents: []xmpp.JingleContent{ct}}); err != nil {
		f.t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if tr := f.bob.transfer(f.sid); tr != nil {
			return tr
		}
		if time.Now().After(deadline) {
			f.t.Fatal("bob has no file on offer")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (f *fileOfferTest) hash() xmpp.Hash {
	h := xmpp.NewFileHash()
	h.Write(f.data)
	return xmpp.FileHash(h)
}

// next is alice's next Jingle IQ of the session.
func (f *fileOfferTest) next() xmpp.JingleIQ {
	f.t.Helper()
	for {
		select {
		case ev := <-f.alice.Events():
			if je, ok := ev.(xmpp.JingleEvent); ok && je.Jingle.SID == f.sid {
				return je.Jingle
			}
		case <-f.ctx.Done():
			f.t.Fatal("no Jingle IQ from bob")
		}
	}
}

// waitState waits for bob's transfer row to reach state.
func (f *fileOfferTest) waitState(tr *fileTransfer, state string) {
	f.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		tr.mu.Lock()
		got, reason := tr.state, tr.reason
		tr.mu.Unlock()
		if got == state {
			return
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("transfer %s (%s), want %s", got, reason, state)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestReceiveFileOverJingle: a file offered over an in-band bytestream
// and accepted lands whole in the downloads directory, under its own name
// only, and bob ends the session.
func TestReceiveFileOverJingle(t *testing.T) {
	f := newFileOfferTest(t)
	tr := f.offer(&xmpp.IBBTransport{BlockSize: xmpp.IBBBlockSize, SID: "ibb-1"}, f.hash())
	if err := tr.accept(); err != nil {
		t.Fatal(err)
	}
	accept := f.next()
	if accept.Action != xmpp.JingleActionSessionAccept || accept.Contents[0].IBB == nil || accept.Contents[0].IBB.SID != "ibb-1" {
		t.Fatalf("got %+v, want a session-accept over ibb-1", accept)
	}
	if err := f.alice.SendIBB(f.ctx, f.bob.client.Load().FullJID(), "ibb-1", accept.Contents[0].IBB.BlockSize, bytes.NewReader(f.data), nil); err != nil {
		t.Fatal(err)
	}
	if end := f.next(); end.Action != xmpp.JingleActionSessionTerminate || end.Reason == nil || end.Reason.Condition != xmpp.ReasonSuccess {
		t.Fatalf("got %+v, want a session-terminate for success", end)
	}
	f.waitState(tr, "received")
	got, err := os.ReadFile(filepath.Join(f.dir, "photo.bin"))
	if err != nil || !bytes.Equal(got, f.data) {
		t.Fatalf("saved file: %d bytes, %v", len(got), err)
	}
}

// TestReceiveFileReplacesTransport: offered over a transport kage doesn't
// do, accepting asks for an in-band bytestream instead, and the session is
// accepted once the sender agrees.
func TestReceiveFileReplacesTransport(t *testing.T) {
	f := newFileOfferTest(t)
	tr := f.offer(nil, f.hash())
	if err := tr.accept(); err != nil {
		t.Fatal(err)
	}
	replace := f.next()
	if replace.Action != xmpp.JingleActionTransportReplace || replace.Contents[0].IBB == nil {
		t.Fatalf("got %+v, want a transport-replace to IBB", replace)
	}
	ibb := *replace.Contents[0].IBB
	if err := f.alice.SendTransportAccept(f.ctx, f.bob.client.Load().FullJID(), f.sid, xmpp.JingleContent{Creator: "initiator", Name: "f", IBB: &ibb}); err != nil {
		t.Fatal(err)
	}
	if accept := f.next(); accept.Action != xmpp.JingleActionSessionAccept || accept.Contents[0].IBB == nil || accept.Contents[0].IBB.SID != ibb.SID {
		t.Fatalf("got %+v, want a session-accept over %s", accept, ibb.SID)
	}
	if err := f.alice.SendIBB(f.ctx, f.bob.client.Load().FullJID(), ibb.SID, ibb.BlockSize, bytes.NewReader(f.data), nil); err != nil {
		t.Fatal(err)
	}
	f.waitState(tr, "received")
}

// TestReceiveFileDamaged: a file whose hash isn't the one offered is
// thrown away, and the session ended with media-error.
func TestReceiveFileDamaged(t *testing.T) {
	f := newFileOfferTest(t)
	tr := f.offer(&xmpp.IBBTransport{BlockSize: xmpp.IBBBlockSize, SID: "ibb-1"}, xmpp.Hash{Algo: "sha-256", Value: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="})
	if err := tr.accept(); err != nil {
		t.Fatal(err)
	}
	f.next()
	if err := f.alice.SendIBB(f.ctx, f.bob.client.Load().FullJID(), "ibb-1", xmpp.IBBBlockSize, bytes.NewReader(f.data), nil); err != nil {
		t.Fatal(err)
	}
	if end := f.next(); end.Action != xmpp.JingleActionSessionTerminate || end.Reason == nil || end.Reason.Condition != xmpp.ReasonMediaError {
		t.Fatalf("got %+v, want a session-terminate for media-error", end)
	}
	f.waitState(tr, "failed")
	if entries, _ := os.ReadDir(f.dir); len(entries) != 0 {
		t.Errorf("left %d files behind", len(entries))
	}
}

// TestDeclineFile: a declined offer ends the session with decline.
func TestDeclineFile(t *testing.T) {
	f := newFileOfferTest(t)
	tr := f.offer(&xmpp.IBBTransport{BlockSize: xmpp.IBBBlockSize, SID: "ibb-1"}, f.hash())
	if err := tr.decline(); err != nil {
		t.Fatal(err)
	}
	if end := f.next(); end.Action != xmpp.JingleActionSessionTerminate || end.Reason == nil || end.Reason.Condition != xmpp.ReasonDecline {
		t.Fatalf("got %+v, want a session-terminate for decline", end)
	}
	if f.bob.transfer(f.sid) != nil {
		t.Error("declined offer still kept")
	}
}

// TestCancelFileOffered: an offer the sender withdraws shows as cancelled.
func TestCancelFileOffered(t *testing.T) {
	f := newFileOfferTest(t)
	tr := f.offer(&xmpp.IBBTransport{BlockSize: xmpp.IBBBlockSize, SID: "ibb-1"}, f.hash())
	if err := f.alice.SendSessionTerminate(f.ctx, f.bob.client.Load().FullJID(), f.sid, &xmpp.JingleReason{Condition: xmpp.ReasonCancel}); err != nil {
		t.Fatal(err)
	}
	f.waitState(tr, "cancelled")
}

// waitTransfer waits for s to have transfer sid on offer to it.
func waitTransfer(t *testing.T, s *accountSession, sid string) *fileTransfer {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if tr := s.transfer(sid); tr != nil {
			return tr
		}
		if time.Now().After(deadline) {
			t.Fatal("no file on offer")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// directSendTest is alice's daemon sending bob's a file.
func directSendTest(t *testing.T) (ctx context.Context, alice, bob *accountSession, path string, data []byte) {
	t.Setenv("XDG_DOWNLOAD_DIR", t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	tlsConfig := devtestTLSConfig(t)
	aliceJID, alicePW := newThrowawayAccount(ctx, t, tlsConfig)
	bobJID, bobPW := newThrowawayAccount(ctx, t, tlsConfig)
	alice = newCallTestSession(t, ctx, aliceJID, alicePW)
	bob = newCallTestSession(t, ctx, bobJID, bobPW)
	go listen(ctx, nil, 0, alice)
	go listen(ctx, nil, 0, bob)
	bobFull := bob.client.Load().FullJID()
	alice.setRosterPresence(bobJID, bobFull[len(bobJID)+1:], ui.PresenceOnline)
	data = make([]byte, 30*xmpp.IBBBlockSize+5)
	rand.Read(data)
	path = filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return ctx, alice, bob, path, data
}

// onlyTransfer is s's one transfer.
func onlyTransfer(t *testing.T, s *accountSession) *fileTransfer {
	t.Helper()
	var found *fileTransfer
	s.transfers.Range(func(_, v any) bool {
		found = v.(*fileTransfer)
		return false
	})
	if found == nil {
		t.Fatal("no transfer")
	}
	return found
}

// TestSendFileDirect: a file one kage sends another directly arrives
// whole, and both sides end up done with it. With no OMEMO, it's only
// sent once asked to go unencrypted.
func TestSendFileDirect(t *testing.T) {
	ctx, alice, bob, path, data := directSendTest(t)
	if why, err := alice.sendFileDirect(ctx, nil, 0, alice.client.Load(), bob.account.JID, path, false); why == "" || err != nil {
		t.Fatalf("encrypted without OMEMO: why %q, err %v", why, err)
	}
	alice.transfers.Range(func(any, any) bool {
		t.Fatal("a transfer started though it couldn't be encrypted")
		return false
	})
	if _, err := alice.sendFileDirect(ctx, nil, 0, alice.client.Load(), bob.account.JID, path, true); err != nil {
		t.Fatal(err)
	}
	sent := onlyTransfer(t, alice)
	got := waitTransfer(t, bob, sent.sid)
	if got.offer.FileTransfer.File.MediaType != "text/plain" || got.offer.FileTransfer.File.Size != int64(len(data)) {
		t.Errorf("offered %+v", got.offer.FileTransfer.File)
	}
	if err := got.accept(); err != nil {
		t.Fatal(err)
	}
	f := &fileOfferTest{t: t}
	f.waitState(got, "received")
	f.waitState(sent, "sent")
	saved, err := os.ReadFile(got.destPath())
	if err != nil || !bytes.Equal(saved, data) {
		t.Fatalf("saved %d bytes, %v", len(saved), err)
	}
	wentDirect(t, sent, got, true)
}

// wentDirect checks the file went over a data channel, or didn't, and
// that its message says so.
func wentDirect(t *testing.T, sent, got *fileTransfer, want bool) {
	t.Helper()
	wantRoute := ui.RouteInBand
	if want {
		wantRoute = ui.RouteDirect // over loopback
	}
	for _, tr := range []*fileTransfer{sent, got} {
		tr.mu.Lock()
		direct, route := tr.p2pOpen, tr.route
		tr.mu.Unlock()
		if direct != want {
			t.Errorf("incoming %v: over a data channel %v, want %v", tr.incoming, direct, want)
		}
		if route != wantRoute {
			t.Errorf("incoming %v: route %q, want %q", tr.incoming, route, wantRoute)
		}
		rows, err := tr.sess.db.ListMessagesByRoster(context.Background(), storage.ListMessagesByRosterParams{
			AccountJid: tr.sess.account.JID, RosterJid: nullString(tr.peer), StanzaType: "file",
		})
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(rows, func(r storage.Message) bool { return r.ID == tr.rowID })
		if i < 0 {
			t.Fatalf("incoming %v: no stored row", tr.incoming)
		}
		if msg := fileTransferMessage(rows[i], ""); msg.File.Route != wantRoute || msg.File.Encrypted != (tr.key != nil) {
			t.Errorf("incoming %v: stored as %+v", tr.incoming, *msg.File)
		}
	}
}

// TestSendFileDirectFallsBack: a data channel that doesn't open in time
// is replaced by an in-band bytestream, and the file arrives whole.
func TestSendFileDirectFallsBack(t *testing.T) {
	ctx, alice, bob, path, data := directSendTest(t)
	timeout := p2pConnectTimeout
	p2pConnectTimeout = time.Millisecond
	t.Cleanup(func() { p2pConnectTimeout = timeout })
	if _, err := alice.sendFileDirect(ctx, nil, 0, alice.client.Load(), bob.account.JID, path, true); err != nil {
		t.Fatal(err)
	}
	sent := onlyTransfer(t, alice)
	got := waitTransfer(t, bob, sent.sid)
	if got.offer.Transport == nil || got.offer.Transport.SCTPMap == nil {
		t.Fatalf("offered %+v, want a data channel", got.offer)
	}
	if err := got.accept(); err != nil {
		t.Fatal(err)
	}
	f := &fileOfferTest{t: t}
	f.waitState(got, "received")
	f.waitState(sent, "sent")
	saved, err := os.ReadFile(got.destPath())
	if err != nil || !bytes.Equal(saved, data) {
		t.Fatalf("saved %d bytes, %v", len(saved), err)
	}
	wentDirect(t, sent, got, false)
}

// TestSendFileDirectDeclined: a file declined shows as declined to its
// sender, and one withdrawn as cancelled to its receiver.
func TestSendFileDirectDeclined(t *testing.T) {
	ctx, alice, bob, path, _ := directSendTest(t)
	f := &fileOfferTest{t: t}
	if _, err := alice.sendFileDirect(ctx, nil, 0, alice.client.Load(), bob.account.JID, path, true); err != nil {
		t.Fatal(err)
	}
	sent := onlyTransfer(t, alice)
	if err := waitTransfer(t, bob, sent.sid).decline(); err != nil {
		t.Fatal(err)
	}
	f.waitState(sent, "declined")

	if _, err := alice.sendFileDirect(ctx, nil, 0, alice.client.Load(), bob.account.JID, path, true); err != nil {
		t.Fatal(err)
	}
	sent = onlyTransfer(t, alice)
	got := waitTransfer(t, bob, sent.sid)
	if err := sent.cancel(); err != nil {
		t.Fatal(err)
	}
	f.waitState(got, "cancelled")
	f.waitState(sent, "cancelled")
}

// TestFileOfferPeerWentOffline: an offer not yet answered fails once the
// device it's offered to goes offline, which a daemon restarting does,
// forgetting what it was offered.
func TestFileOfferPeerWentOffline(t *testing.T) {
	ctx, alice, bob, path, _ := directSendTest(t)
	f := &fileOfferTest{t: t}
	if _, err := alice.sendFileDirect(ctx, nil, 0, alice.client.Load(), bob.account.JID, path, true); err != nil {
		t.Fatal(err)
	}
	sent := onlyTransfer(t, alice)
	alice.transferPeerWentOffline(bob.account.JID + "/elsewhere")
	alice.transferPeerWentOffline("carol@localhost")
	time.Sleep(100 * time.Millisecond)
	f.waitState(sent, "offered")
	alice.transferPeerWentOffline(sent.remoteJID)
	f.waitState(sent, "failed")
}

// TestSendFileDirectNoDevice: with no device of theirs taking files
// directly, nothing is sent.
func TestSendFileDirectNoDevice(t *testing.T) {
	ctx, alice, bob, path, _ := directSendTest(t)
	alice.setRosterPresence(bob.account.JID, "nowhere", ui.PresenceOnline)
	alice.mutateRoster(func(entries map[string]rosterEntry) {
		e := entries[bob.account.JID]
		e.Resources = nil
		entries[bob.account.JID] = e
	})
	if _, err := alice.sendFileDirect(ctx, nil, 0, alice.client.Load(), bob.account.JID, path, true); err != errNoFileDevice {
		t.Errorf("err = %v, want %v", err, errNoFileDevice)
	}
}

// TestReceiveFileKeyUnreadable: an encrypted offer whose key bob can't
// decrypt is refused as a security error, never taken unencrypted.
func TestReceiveFileKeyUnreadable(t *testing.T) {
	f := newFileOfferTest(t)
	ct := xmpp.JingleContent{
		Creator: "initiator", Name: "f", Senders: "initiator",
		FileTransfer: &xmpp.FileTransferDescription{File: xmpp.JingleFile{Name: "a.bin", Size: int64(len(f.data))}},
		IBB:          &xmpp.IBBTransport{BlockSize: xmpp.IBBBlockSize, SID: "ibb-1"},
		Security: xmpp.NewOmemoSecurity("f", xmpp.EncodeOmemoMessageV1(&omemolib.EncryptedMessage{
			Sender: omemolib.Device{JID: f.alice.JID.Bare().String(), ID: 1},
			Keys:   []omemolib.RecipientKey{{Device: 12345, Data: []byte("not a key")}},
			IV:     make([]byte, 12),
		})),
	}
	if err := f.alice.SendSessionInitiate(f.ctx, f.bob.client.Load().FullJID(), xmpp.JingleIQ{SID: f.sid, Contents: []xmpp.JingleContent{ct}}); err != nil {
		t.Fatal(err)
	}
	if end := f.next(); end.Action != xmpp.JingleActionSessionTerminate || end.Reason == nil || end.Reason.Condition != xmpp.ReasonSecurityError {
		t.Fatalf("got %+v, want a session-terminate for security-error", end)
	}
	if f.bob.transfer(f.sid) != nil {
		t.Error("unreadable offer kept")
	}
}

// TestSendFileDirectEncrypted: with OMEMO on both sides, a file sent
// directly goes encrypted, and arrives whole.
func TestSendFileDirectEncrypted(t *testing.T) {
	ctx, alice, bob, path, data := directSendTest(t)
	setupOmemo(ctx, alice)
	setupOmemo(ctx, bob)
	if alice.omemoV1() == nil || bob.omemoV1() == nil {
		t.Fatal("no legacy OMEMO")
	}
	verifyAnother(t, bob, alice.account.JID)
	if why, err := alice.sendFileDirect(ctx, nil, 0, alice.client.Load(), bob.account.JID, path, false); why != "" || err != nil {
		t.Fatalf("not sent encrypted: why %q, err %v", why, err)
	}
	sent := onlyTransfer(t, alice)
	got := waitTransfer(t, bob, sent.sid)
	if hist := loadHistory(ctx, bob, alice.account.JID, "alice"); len(hist) != 1 || hist[0].UntrustedKey == "" {
		t.Errorf("the offer from a device waiting for trust isn't marked: %+v", hist)
	}
	if sent.key == nil || !bytes.Equal(got.key, sent.key) || !bytes.Equal(got.iv, sent.iv) {
		t.Fatalf("keys: sent %x/%x, got %x/%x", sent.key, sent.iv, got.key, got.iv)
	}
	if err := got.accept(); err != nil {
		t.Fatal(err)
	}
	f := &fileOfferTest{t: t}
	f.waitState(got, "received")
	f.waitState(sent, "sent")
	saved, err := os.ReadFile(got.destPath())
	if err != nil || !bytes.Equal(saved, data) {
		t.Fatalf("saved %d bytes, %v", len(saved), err)
	}
	wentDirect(t, sent, got, true)
}
