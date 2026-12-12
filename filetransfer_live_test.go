//go:build integration

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jim-ww/kage/xmpp"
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
	alice, err := xmpp.Dial(ctx, "alice@localhost", "alicepw", devtestTLSConfig(t))
	if err != nil {
		t.Fatalf("dial alice: %v", err)
	}
	t.Cleanup(func() { alice.Close() })
	bob := newCallTestSession(t, ctx, "bob@localhost", "bobpw")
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
