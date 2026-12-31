package main

// Files sent over Jingle (XEP-0234), directly over a WebRTC data channel
// (XEP-0343) where both ends can, else through in-band bytestreams
// (XEP-0261): the daemon's side of each transfer, shown in its chat as a
// message whose state follows the transfer's.

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jim-ww/kage/crypto/aesgcm"
	"github.com/jim-ww/kage/daemon"
	"github.com/jim-ww/kage/ipc"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/textsafe"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
	omemolib "github.com/jim-ww/omemo-go"
)

// maxIBBBlockSize is the biggest block taken: XEP-0261's schema holds
// block-size to a short.
const maxIBBBlockSize = 32767

// checksumWait is how long a file whose hash wasn't offered waits for the
// sender's <checksum/> once it's all here.
const checksumWait = 10 * time.Second

// p2pConnectTimeout is how long a data channel has to open before its
// sender asks for an in-band bytestream in its place (XEP-0166 §7.2.15);
// replaceWait how long, after that, its receiver waits to be asked, and
// the sender for the answer.
var (
	p2pConnectTimeout = 30 * time.Second
	replaceWait       = 30 * time.Second
)

// fileTransfer is one file offered to us or by us over Jingle.
type fileTransfer struct {
	srv        *ipc.Server
	accountIdx int
	sess       *accountSession
	client     *xmpp.Client
	sid        string
	peer       string // bare JID: the chat
	remoteJID  string // the peer's device, every stanza's address
	incoming   bool
	offer      xmpp.JingleContent // the content as offered
	rowID      int64
	msgID      string

	// checksum gets the sender's <checksum/> hashes (XEP-0234 §8.2).
	checksum chan []xmpp.Hash

	// key and iv encrypt the bytestream (XEP-0391), nil if it's plain.
	key, iv []byte

	mu       sync.Mutex
	state    string
	reason   string
	path     string // where the file is saved to (once it's whole), or sent from
	ibb      xmpp.IBBTransport
	sink     *receiveSink
	opener   io.WriteCloser     // decrypts the bytestream into sink, if encrypted
	w        io.Writer          // what the bytestream is written to: opener, or sink
	done     <-chan error       // the bytestream's end
	stop     context.CancelFunc // ends the transfer's goroutine
	peerEnd  *xmpp.JingleReason // set once the peer terminated the session
	canceled bool               // we cancelled it
	failure  *xmpp.JingleReason // why it failed on our side, told the peer
	route    string             // how the file goes, "" until known (ui.Route*)

	// p2p is the data channel the file goes over, nil over an in-band
	// bytestream. Once p2pOpen, bytes may have gone over it, so it's
	// never replaced.
	p2p     *dataChannelPeer
	p2pOpen bool
	// early is the sender's candidates trickled before we accepted.
	early []xmpp.ICECandidate
	// replaced is closed once the receiver gave the data channel up for
	// an in-band bytestream, its end then on done.
	replaced chan struct{}
	// ibbAccepted gets the receiver's in-band bytestream answering the
	// sender's transport-replace.
	ibbAccepted chan xmpp.IBBTransport

	// ended is closed once the peer terminated the session.
	ended   chan struct{}
	endOnce sync.Once
}

// fileMessageID is a transfer's message ID: its session's, which outlives
// the daemon in storage.
func fileMessageID(sid string) string { return "jingle-ft:" + sid }

// newTransferSID is a random session or bytestream ID.
func newTransferSID() string {
	b := make([]byte, 12)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// forget drops the transfer, and its data channel if it has one.
func (t *fileTransfer) forget() {
	t.sess.transfers.Delete(t.sid)
	t.closeP2P()
}

// closeP2P closes the transfer's data channel, if it has one.
func (t *fileTransfer) closeP2P() {
	t.mu.Lock()
	p := t.p2p
	t.mu.Unlock()
	if p != nil {
		p.close()
	}
}

// transfer is accountIdx's transfer of session sid, nil if none.
func (s *accountSession) transfer(sid string) *fileTransfer {
	t, _ := s.transfers.Load(sid)
	ft, _ := t.(*fileTransfer)
	return ft
}

// fileOffer is a session-initiate's file, if it offers one.
func fileOffer(jingle xmpp.JingleIQ) (xmpp.JingleContent, bool) {
	for _, ct := range jingle.Contents {
		if ct.FileTransfer != nil {
			return ct, true
		}
	}
	return xmpp.JingleContent{}, false
}

// fileName is the name an offered file is saved under: its last path
// element only (XEP-0234 §12), never empty or hidden.
func fileName(offered string) string {
	name := offered
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.TrimLeft(textsafe.FileName(name), ".")
	if name == "" {
		return "file"
	}
	return name
}

// fileVerdict is how a Jingle IQ of transfer t is answered (see
// accountSession.jingleVerdict).
func (t *fileTransfer) verdict(from string, jingle xmpp.JingleIQ) xmpp.JingleVerdict {
	if from != t.remoteJID {
		return xmpp.JingleUnknownSession
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	switch jingle.Action {
	case xmpp.JingleActionSessionInitiate:
		return xmpp.JingleOutOfOrder
	case xmpp.JingleActionSessionAccept:
		if t.incoming || t.state != "offered" {
			return xmpp.JingleOutOfOrder
		}
	}
	return xmpp.JingleOK
}

// handleFileOffer takes a session-initiate offering a file: one kage can't
// take is terminated, any other shown in its chat to be accepted or
// declined there.
func (s *accountSession) handleFileOffer(ctx context.Context, srv *ipc.Server, accountIdx int, ev xmpp.JingleEvent) {
	client, err := s.liveClient()
	if err != nil {
		return
	}
	ct, _ := fileOffer(ev.Jingle)
	refuse := func(cond, text string) {
		slog.Info("refusing file offer", "sid", ev.Jingle.SID, "from", ev.From, "reason", text)
		if err := client.SendSessionTerminate(ctx, ev.From, ev.Jingle.SID, &xmpp.JingleReason{Condition: cond, Text: text}); err != nil {
			slog.Warn("refusing file offer", "sid", ev.Jingle.SID, "err", err)
		}
	}
	switch {
	case len(ev.Jingle.Contents) != 1:
		refuse(xmpp.ReasonFailedApplication, "one file per session only")
		return
	case ct.Creator != "initiator" || ct.Senders != "initiator" && ct.Senders != "":
		// A request for a file of ours (XEP-0234 §6.2).
		refuse(xmpp.ReasonFailedApplication, "no files to offer")
		return
	}
	var key, iv []byte
	var untrusted string
	var keyErr error
	if ct.Security != nil {
		key, iv, untrusted, keyErr = s.transportKey(ctx, ev.From, ct.Security)
	}

	peer := bareJID(ev.From)
	f := ct.FileTransfer.File
	t := &fileTransfer{
		srv: srv, accountIdx: accountIdx, sess: s, client: client,
		sid: ev.Jingle.SID, peer: peer, remoteJID: ev.From, incoming: true, offer: ct,
		msgID: fileMessageID(ev.Jingle.SID), checksum: make(chan []xmpp.Hash, 1), state: "offered",
		ended: make(chan struct{}), key: key, iv: iv,
	}
	if keyErr != nil {
		// Never taken unencrypted instead (XEP-0391 §7): shown failed.
		t.state, t.reason = "failed", keyErr.Error()
	}
	name := fileName(f.Name)
	id, err := s.db.InsertFileTransfer(ctx, storage.InsertFileTransferParams{
		AccountJid:    s.account.JID,
		Sent:          false,
		RosterJid:     nullString(peer),
		IDAttr:        nullString(t.msgID),
		FileName:      nullString(name),
		FileSize:      sql.NullInt64{Int64: f.Size, Valid: true},
		FileState:     nullString(t.state),
		FileReason:    nullString(t.reason),
		FileEncrypted: key != nil,
		UntrustedKey:  nullString(untrusted),
	})
	if err != nil {
		slog.Warn("persisting file offer", "sid", t.sid, "err", err)
		refuse(xmpp.ReasonGeneralError, "")
		return
	}
	t.rowID = id
	msg := ui.Message{
		ID: t.msgID, StoreID: id, Author: s.rosterName(peer), SentAt: time.Now(), UntrustedKey: untrusted,
		File: &ui.FileTransferInfo{Name: name, Size: f.Size, State: t.state, Reason: t.reason, Encrypted: key != nil},
	}
	if keyErr != nil {
		refuse(xmpp.ReasonSecurityError, keyErr.Error())
		broadcast(srv, ui.IncomingMessageMsg{AccountIdx: accountIdx, From: peer, Message: msg})
		return
	}
	if _, loaded := s.transfers.LoadOrStore(t.sid, t); loaded {
		return
	}
	slog.Info("file offered", "sid", t.sid, "from", ev.From, "size", f.Size, "encrypted", key != nil)
	broadcast(srv, ui.IncomingMessageMsg{AccountIdx: accountIdx, From: peer, Message: msg})
	countUnread(ctx, srv, s, peer, []ui.Message{msg})
	if shouldNotify(s.account.JID, peer, false, false) {
		daemon.Notify(s.rosterName(peer), "wants to send you "+name)
	}
}

// transportKey decrypts the transport key and IV of a file offered by
// from with sec (XEP-0396); for untrusted, see checkSenderTrust.
func (s *accountSession) transportKey(ctx context.Context, from string, sec *xmpp.JETSecurity) (key, iv []byte, untrusted string, err error) {
	elem, ok := sec.OmemoKey()
	if !ok {
		return nil, nil, "", errors.New("it's encrypted in a way kage doesn't support")
	}
	mgr := s.omemoV1()
	if mgr == nil {
		s.waitOmemoReady(ctx, omemoSetupGrace)
		if mgr = s.omemoV1(); mgr == nil {
			return nil, nil, "", errors.New("couldn't decrypt it: OMEMO isn't ready")
		}
	}
	// The key is only taken from the device of the session's initiator
	// (XEP-0391 §7): the message's sender is the stanza's.
	enc, err := xmpp.DecodeOmemoMessageV1(elem, bareJID(from))
	if err == nil {
		var d omemolib.Decrypted
		d, untrusted, err = decryptOmemoMessage(ctx, s, omemolib.ProtocolV1, mgr, enc)
		key = d.TransportKey
	}
	if err != nil {
		slog.Warn("decrypting a file's transport key", "from", from, "err", err)
		return nil, nil, "", errors.New("couldn't decrypt it")
	}
	if len(key) != 16 || len(enc.IV) != aesgcm.StreamIVSize {
		return nil, nil, "", errors.New("couldn't decrypt it: its key isn't AES-128-GCM's")
	}
	return key, enc.IV, untrusted, nil
}

// setState records the transfer's new state and tells every TUI. path, if
// not "", is where the file is now.
func (t *fileTransfer) setState(state, reason, path string) {
	t.mu.Lock()
	t.state, t.reason = state, reason
	if path != "" {
		t.path = path
	}
	path, route := t.path, t.route
	t.mu.Unlock()
	if err := t.sess.db.UpdateFileTransfer(context.Background(), storage.UpdateFileTransferParams{
		AccountJid: t.sess.account.JID,
		ID:         t.rowID,
		FileState:  nullString(state),
		FilePath:   nullString(path),
		FileReason: nullString(reason),
		FileRoute:  nullString(route),
	}); err != nil {
		slog.Warn("persisting file transfer", "sid", t.sid, "err", err)
	}
	info := ui.FileTransferInfo{
		Name: t.name(), Size: t.offer.FileTransfer.File.Size, State: state, Reason: reason,
		Encrypted: t.key != nil, Route: route,
	}
	var attachments []string
	if state == "received" || state == "sent" {
		attachments = []string{path}
	}
	broadcast(t.srv, ui.FileTransferUpdatedMsg{AccountIdx: t.accountIdx, Chat: t.peer, ID: t.msgID, File: info, Attachments: attachments})
}

// setRoute records how the file goes, and tells every TUI.
func (t *fileTransfer) setRoute(route string) {
	t.mu.Lock()
	t.route = route
	state, reason := t.state, t.reason
	t.mu.Unlock()
	t.setState(state, reason, "")
}

func (t *fileTransfer) name() string { return fileName(t.offer.FileTransfer.File.Name) }

// terminate ends the session with reason, unless the peer did already.
func (t *fileTransfer) terminate(cond, text string) {
	t.mu.Lock()
	ended := t.peerEnd != nil
	t.mu.Unlock()
	if ended {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := t.client.SendSessionTerminate(ctx, t.remoteJID, t.sid, &xmpp.JingleReason{Condition: cond, Text: text}); err != nil {
		slog.Warn("terminating file transfer", "sid", t.sid, "err", err)
	}
}

// FileTransferAction accepts, declines or cancels the transfer that is
// message id in chat.
func (a *adapter) FileTransferAction(accountIdx int, chat, id string, action ui.FileTransferAction) error {
	s, err := a.session(accountIdx)
	if err != nil {
		return err
	}
	sid, ok := strings.CutPrefix(id, "jingle-ft:")
	t := s.transfer(sid)
	if !ok || t == nil || t.peer != chat {
		return errors.New("that file transfer is over")
	}
	switch action {
	case ui.FileTransferAccept:
		return t.accept()
	case ui.FileTransferDecline:
		return t.decline()
	case ui.FileTransferCancel:
		return t.cancel()
	}
	return fmt.Errorf("unknown file transfer action %q", action)
}

// decline turns down a file offered.
func (t *fileTransfer) decline() error {
	t.mu.Lock()
	offered := t.incoming && t.state == "offered"
	t.mu.Unlock()
	if !offered {
		return errors.New("that file isn't on offer")
	}
	t.forget()
	t.terminate(xmpp.ReasonDecline, "")
	t.setState("declined", "", "")
	return nil
}

// cancel stops a transfer going on, or declines one offered.
func (t *fileTransfer) cancel() error {
	t.mu.Lock()
	state, stop := t.state, t.stop
	t.canceled = true
	t.mu.Unlock()
	if state == "offered" && t.incoming {
		return t.decline()
	}
	if state == "offered" {
		// Withdrawn before they answered.
		t.forget()
		t.terminate(xmpp.ReasonCancel, "")
		t.setState("cancelled", "", "")
		return nil
	}
	if stop == nil {
		return errors.New("that file transfer is over")
	}
	stop()
	return nil
}

// accept takes the file offered: saved as it comes into the downloads
// directory, under a name of its own until it's whole. Offered over a
// data channel it's taken over one, unless one can't be set up; over
// another transport than that or an in-band bytestream, an in-band one is
// asked for in its place first (XEP-0166 §7.2.15).
func (t *fileTransfer) accept() error {
	t.mu.Lock()
	if !t.incoming || t.state != "offered" {
		t.mu.Unlock()
		return errors.New("that file isn't on offer")
	}
	t.state = "receiving"
	t.mu.Unlock()

	fail := func(err error) error {
		t.forget()
		t.terminate(xmpp.ReasonGeneralError, "")
		t.setState("failed", err.Error(), "")
		return err
	}
	client, err := t.sess.liveClient()
	if err != nil {
		t.mu.Lock()
		t.state = "offered"
		t.mu.Unlock()
		return err
	}
	t.mu.Lock()
	t.client = client
	t.mu.Unlock()
	dir, err := ui.DownloadsDir()
	if err != nil {
		return fail(err)
	}
	dest := ui.UniqueDestPath(dir, t.name())
	f, err := os.OpenFile(dest+".part", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fail(err)
	}
	file := t.offer.FileTransfer.File
	sink := newReceiveSink(f, file.Size, xmpp.NewHashCheck(append(slices.Clone(file.Hashes), file.HashUsed...)))
	sink.progress = t.progress("receiving "+t.name(), file.Size)
	var w io.Writer = sink
	var opener io.WriteCloser
	if t.key != nil {
		if opener, err = aesgcm.NewOpenWriter(t.key, t.iv, sink); err != nil {
			f.Close()
			os.Remove(dest + ".part")
			return fail(err)
		}
		w = opener
	}

	ctx, stop := context.WithCancel(context.Background())
	t.mu.Lock()
	t.path, t.sink, t.opener, t.w, t.stop = dest, sink, opener, w, stop
	t.mu.Unlock()
	sendCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if tr := t.offer.Transport; tr != nil && tr.SCTPMap != nil {
		answer, err := t.answerDataChannel(sendCtx, ctx)
		if err == nil {
			go recoverAndLog(t.sess.account.JID, "file transfer", func() { t.receive(ctx) })
			if err := t.client.SendSessionAccept(sendCtx, t.remoteJID, xmpp.JingleIQ{SID: t.sid, Contents: []xmpp.JingleContent{{
				Creator: t.offer.Creator, Name: t.offer.Name, Senders: t.offer.Senders,
				FileTransfer: t.offer.FileTransfer, Transport: answer,
			}}}); err != nil {
				t.failWith(xmpp.ReasonGeneralError, err.Error())
				return err
			}
			t.p2p.sentTransport()
			t.setState("receiving", "", "")
			return nil
		}
		slog.Info("file transfer: no data channel, asking for an in-band bytestream", "sid", t.sid, "err", err)
	}

	replace := t.offer.IBB == nil
	ibb := xmpp.IBBTransport{BlockSize: xmpp.IBBBlockSize, SID: newTransferSID()}
	if !replace {
		ibb.SID = t.offer.IBB.SID
		if t.offer.IBB.BlockSize > 0 {
			ibb.BlockSize = min(t.offer.IBB.BlockSize, maxIBBBlockSize)
		}
	}
	t.mu.Lock()
	t.ibb, t.route = ibb, ui.RouteInBand
	t.done = t.client.AcceptIBB(t.remoteJID, ibb.SID, ibb.BlockSize, w)
	t.mu.Unlock()
	go recoverAndLog(t.sess.account.JID, "file transfer", func() { t.receive(ctx) })

	content := xmpp.JingleContent{Creator: t.offer.Creator, Name: t.offer.Name, IBB: &ibb}
	if replace {
		err = t.client.SendTransportReplace(sendCtx, t.remoteJID, t.sid, content)
	} else {
		err = t.sendAccept(sendCtx, ibb)
	}
	if err != nil {
		t.failWith(xmpp.ReasonGeneralError, err.Error())
		return err
	}
	t.setState("receiving", "", "")
	return nil
}

// sendAccept accepts the session, over ibb.
func (t *fileTransfer) sendAccept(ctx context.Context, ibb xmpp.IBBTransport) error {
	return t.client.SendSessionAccept(ctx, t.remoteJID, xmpp.JingleIQ{SID: t.sid, Contents: []xmpp.JingleContent{{
		Creator: t.offer.Creator, Name: t.offer.Name, Senders: t.offer.Senders,
		FileTransfer: t.offer.FileTransfer, IBB: &ibb,
	}}})
}

// progress is what reports a transfer's progress to every TUI, at most
// every quarter second.
func (t *fileTransfer) progress(label string, total int64) func(int64) {
	var last time.Time
	return func(n int64) {
		if now := time.Now(); now.Sub(last) >= 250*time.Millisecond || n == total {
			last = now
			broadcast(t.srv, ui.FileTransferProgressMsg{ID: t.msgID, Label: label, Sent: n, Total: total})
		}
	}
}

// receive waits for the file to be whole, or the transfer to be stopped,
// and settles it.
func (t *fileTransfer) receive(ctx context.Context) {
	defer broadcast(t.srv, ui.FileTransferDoneMsg{ID: t.msgID})
	defer t.forget()
	t.mu.Lock()
	done, replaced, sink, opener := t.done, t.replaced, t.sink, t.opener
	t.mu.Unlock()

	idle := time.NewTicker(receiveIdle / 4)
	defer idle.Stop()
	var err error
wait:
	for {
		select {
		case err = <-done:
			break wait
		case now := <-idle.C:
			if sink.idleFor(now) >= receiveIdle {
				err = fmt.Errorf("nothing arrived for %s", receiveIdle)
				break wait
			}
		case <-replaced:
			// In-band now: its end, not the data channel's.
			t.mu.Lock()
			done = t.done
			t.mu.Unlock()
			replaced = nil
		case <-t.client.Done():
			err = errors.New("connection lost")
			break wait
		case <-ctx.Done():
			// The bytestream may have closed first: what the sender
			// terminated after, or we cancelled too late, is here.
			select {
			case err = <-done:
			default:
				err = context.Canceled
			}
			break wait
		}
	}
	if err != nil {
		t.client.ForgetIBB(t.remoteJID, t.ibbSID())
	}
	sink.f.Close()
	part := t.partPath()
	if err == nil && opener != nil && opener.Close() != nil {
		err = errFileCorrupted
	}
	if err == nil {
		err = t.verify(ctx, sink)
	}
	if err != nil {
		os.Remove(part)
		t.settleFailure(err)
		slog.Info("file not received", "sid", t.sid, "err", err)
		return
	}

	dest := t.destPath()
	if _, statErr := os.Stat(dest); statErr == nil {
		dest = ui.UniqueDestPath(filepath.Dir(dest), filepath.Base(dest))
	}
	if err := os.Rename(part, dest); err != nil {
		os.Remove(part)
		t.terminate(xmpp.ReasonGeneralError, "")
		t.setState("failed", err.Error(), "")
		return
	}
	t.terminate(xmpp.ReasonSuccess, "")
	slog.Info("file received", "sid", t.sid, "size", sink.n)
	t.setState("received", "", dest)
}

var errFileCorrupted = errors.New("the file arrived damaged")

// settleFailure ends a transfer err stopped: as we failed it, cancelled
// it, or the peer ended it, whichever came first.
func (t *fileTransfer) settleFailure(err error) {
	t.mu.Lock()
	peerEnd, canceled, failure := t.peerEnd, t.canceled, t.failure
	t.mu.Unlock()
	switch {
	case failure != nil:
		t.terminate(failure.Condition, failure.Text)
		t.setState("failed", failure.Text, "")
	case canceled:
		t.terminate(xmpp.ReasonCancel, "")
		t.setState("cancelled", "", "")
	case peerEnd != nil:
		t.setState(peerEndState(peerEnd))
	default:
		cond := xmpp.ReasonFailedTransport
		if errors.Is(err, errFileCorrupted) {
			cond = xmpp.ReasonMediaError
		}
		t.terminate(cond, err.Error())
		t.setState("failed", err.Error(), "")
	}
}

// peerEndState is the state, reason and path a transfer the peer
// terminated with reason is left in.
func peerEndState(reason *xmpp.JingleReason) (state, text, path string) {
	switch reason.Condition {
	case xmpp.ReasonCancel:
		return "cancelled", "", ""
	case xmpp.ReasonDecline:
		return "declined", "", ""
	case xmpp.ReasonMediaError:
		return "failed", errFileCorrupted.Error(), ""
	}
	return "failed", terminateReason(reason), ""
}

// verify checks what arrived is the file offered: its size, and its hash
// when the sender gave one, in the offer or a <checksum/> after it.
func (t *fileTransfer) verify(ctx context.Context, sink *receiveSink) error {
	file := t.offer.FileTransfer.File
	if file.Size > 0 && sink.n != file.Size {
		return fmt.Errorf("got %d bytes of %d", sink.n, file.Size)
	}
	if sink.hash == nil {
		return nil
	}
	hashes := file.Hashes
	if !sink.hash.Comparable(hashes) {
		select {
		case hashes = <-t.checksum:
		case <-time.After(checksumWait):
		case <-ctx.Done():
		}
	}
	if ok, known := sink.hash.Matches(hashes); known && !ok {
		return errFileCorrupted
	}
	return nil
}

func (t *fileTransfer) ibbSID() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.ibb.SID
}

func (t *fileTransfer) destPath() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.path
}

func (t *fileTransfer) partPath() string { return t.destPath() + ".part" }

var (
	// unsizedReceiveMax caps a file offered without its size.
	unsizedReceiveMax int64 = 4 << 30
	// receiveIdle is how long a file being received may go without a
	// byte arriving before it's given up: longer than a data channel may
	// take to open and be replaced by an in-band bytestream.
	receiveIdle = 3 * time.Minute
)

// receiveSink is where a file's bytestream is written: the file, its hash
// and the count, refusing more than was offered.
type receiveSink struct {
	f        *os.File
	size     int64 // offered, 0 if not given
	n        int64
	hash     *xmpp.HashCheck
	progress func(int64)
	last     atomic.Int64 // when a byte last arrived (or the sink was made), Unix nanoseconds
}

func newReceiveSink(f *os.File, size int64, hash *xmpp.HashCheck) *receiveSink {
	s := &receiveSink{f: f, size: size, hash: hash}
	s.last.Store(time.Now().UnixNano())
	return s
}

// idleFor is how long nothing has arrived.
func (s *receiveSink) idleFor(now time.Time) time.Duration {
	return now.Sub(time.Unix(0, s.last.Load()))
}

func (s *receiveSink) Write(p []byte) (int, error) {
	if s.size > 0 && s.n+int64(len(p)) > s.size {
		return 0, errors.New("more than the file offered")
	}
	if s.size <= 0 && s.n+int64(len(p)) > unsizedReceiveMax {
		return 0, errors.New("over the 4 GiB limit for a file offered without its size")
	}
	s.last.Store(time.Now().UnixNano())
	n, err := s.f.Write(p)
	if s.hash != nil {
		s.hash.Write(p[:n])
	}
	s.n += int64(n)
	if s.progress != nil {
		s.progress(s.n)
	}
	return n, err
}

// handleTransferJingle acts on a Jingle IQ of transfer t.
func (t *fileTransfer) handleJingle(ctx context.Context, ev xmpp.JingleEvent) {
	switch ev.Jingle.Action {
	case xmpp.JingleActionSessionTerminate:
		reason := ev.Jingle.Reason
		if reason == nil {
			reason = &xmpp.JingleReason{}
		}
		t.mu.Lock()
		t.peerEnd = reason
		state, stop := t.state, t.stop
		t.mu.Unlock()
		t.endOnce.Do(func() { close(t.ended) })
		if stop != nil {
			stop()
			return
		}
		t.forget()
		switch {
		case state != "offered":
		case t.incoming:
			// They withdrew it before it was answered.
			t.setState("cancelled", "", "")
		default:
			t.setState(peerEndState(reason))
		}

	case xmpp.JingleActionSessionAccept:
		t.startSending(ev.Jingle)

	case xmpp.JingleActionTransportInfo:
		for _, ct := range ev.Jingle.Contents {
			if ct.Transport != nil {
				t.remoteCandidates(ct.Transport.Candidates)
			}
		}

	case xmpp.JingleActionTransportAccept:
		if !t.incoming {
			// Our in-band bytestream in place of the data channel.
			t.mu.Lock()
			accepted := t.ibbAccepted
			t.mu.Unlock()
			if accepted != nil && len(ev.Jingle.Contents) > 0 && ev.Jingle.Contents[0].IBB != nil {
				select {
				case accepted <- *ev.Jingle.Contents[0].IBB:
				default:
				}
			}
			return
		}
		// Our transport-replace, accepted: the session can be now.
		t.mu.Lock()
		ibb := t.ibb
		t.mu.Unlock()
		if len(ev.Jingle.Contents) > 0 && ev.Jingle.Contents[0].IBB != nil && ev.Jingle.Contents[0].IBB.BlockSize < ibb.BlockSize {
			ibb.BlockSize = ev.Jingle.Contents[0].IBB.BlockSize
		}
		if err := t.sendAccept(ctx, ibb); err != nil {
			slog.Warn("accepting file transfer", "sid", t.sid, "err", err)
		}

	case xmpp.JingleActionTransportReject:
		if !t.incoming {
			t.failWith(xmpp.ReasonFailedTransport, "couldn't connect directly, and they can't take it through the server")
			return
		}
		t.failWith(xmpp.ReasonUnsupportedTransports, "the sender can't send it through the server")

	case xmpp.JingleActionTransportReplace:
		// To an in-band bytestream before the file's accepted (in place
		// of ours, or of our data channel), or after, in place of a data
		// channel that didn't open, is fine; anything else isn't.
		var ibb *xmpp.IBBTransport
		if len(ev.Jingle.Contents) == 1 {
			ibb = ev.Jingle.Contents[0].IBB
		}
		var ok bool
		if ibb != nil && t.incoming {
			if ok = t.takeIBBReplace(*ibb); ok {
				t.mu.Lock()
				taken := t.ibb
				t.mu.Unlock()
				ibb = &taken
				t.setRoute(ui.RouteInBand)
			}
		} else if ibb != nil {
			t.mu.Lock()
			p := t.p2p
			if ok = t.state == "offered"; ok {
				t.ibb, t.p2p = *ibb, nil
			}
			t.mu.Unlock()
			if ok && p != nil {
				p.close()
			}
		}
		var err error
		if ok {
			err = t.client.SendTransportAccept(ctx, t.remoteJID, t.sid, xmpp.JingleContent{Creator: t.offer.Creator, Name: t.offer.Name, IBB: ibb})
		} else {
			err = t.client.SendTransportReject(ctx, t.remoteJID, t.sid)
		}
		if err != nil {
			slog.Warn("answering transport-replace", "sid", t.sid, "err", err)
		}

	case xmpp.JingleActionSessionInfo:
		if ev.Jingle.Checksum != nil {
			select {
			case t.checksum <- ev.Jingle.Checksum.File.Hashes:
			default:
			}
		}
	}
}

// transferPeerWentOffline fails every offer not yet answered whose peer
// device is fullJID (or every device of a bare JID) gone unavailable: a
// daemon that restarted forgot what it was offered, and would never answer.
func (s *accountSession) transferPeerWentOffline(fullJID string) {
	s.transfers.Range(func(_, v any) bool {
		t := v.(*fileTransfer)
		if t.remoteJID != fullJID && bareJID(t.remoteJID) != fullJID {
			return true
		}
		t.mu.Lock()
		offered := t.state == "offered"
		t.mu.Unlock()
		if offered {
			slog.Info("file transfer peer went offline", "sid", t.sid, "peer", fullJID)
			go t.failWith(xmpp.ReasonConnectivityError, "they went offline")
		}
		return true
	})
}

// failWith ends the transfer as failed for text, telling the peer cond.
func (t *fileTransfer) failWith(cond, text string) {
	t.mu.Lock()
	stop := t.stop
	t.failure = &xmpp.JingleReason{Condition: cond, Text: text}
	t.mu.Unlock()
	if stop != nil {
		stop()
		return
	}
	t.forget()
	t.terminate(cond, text)
	t.setState("failed", text, "")
}

// handleJingleError acts on the peer refusing a Jingle IQ of the transfer:
// any but a session-info or session-terminate ends it.
func (t *fileTransfer) handleJingleError(ev xmpp.JingleErrorEvent) {
	switch ev.Action {
	case xmpp.JingleActionSessionInfo, xmpp.JingleActionSessionTerminate, xmpp.JingleActionTransportInfo:
		return
	}
	cond := ev.JingleCondition
	if cond == "" {
		cond = ev.Condition
	}
	t.mu.Lock()
	t.peerEnd = &xmpp.JingleReason{Condition: xmpp.ReasonGeneralError, Text: "peer refused " + ev.Action + " (" + cond + ")"}
	t.mu.Unlock()
	t.failWith(xmpp.ReasonGeneralError, "peer refused "+ev.Action+" ("+cond+")")
}

// fileTransferMessage is a stored transfer, as a message.
func fileTransferMessage(row storage.Message, chatName string) ui.Message {
	msg := ui.Message{
		ID:      row.Idattr.String,
		StoreID: row.ID,
		Author:  chatName,
		SentAt:  time.Unix(row.Delay, 0),
		IsMe:    row.Sent,

		UntrustedKey: row.Untrustedkey.String,
		File: &ui.FileTransferInfo{
			Name: row.Filename.String, Size: row.Filesize.Int64,
			State: row.Filestate.String, Reason: row.Filereason.String,
			Encrypted: row.Fileencrypted, Route: row.Fileroute.String,
		},
	}
	if row.Sent {
		msg.Author = "me"
	}
	if s := msg.File.State; (s == "received" || s == "sent") && row.Filepath.Valid {
		msg.Attachments = []string{row.Filepath.String}
	}
	return msg
}

// fileOfferName is the content name of a file we offer.
const fileOfferName = "a-file-offer"

// receivesFiles is whether features cover taking a file over Jingle as
// kage sends it.
func receivesFiles(features []string) bool {
	for _, f := range []string{"urn:xmpp:jingle:1", xmpp.JingleFileTransferFeature, xmpp.JingleIBBFeature} {
		if !slices.Contains(features, f) {
			return false
		}
	}
	return true
}

// fileTransferDevice is the full JID of peer's first online device that
// takes files over Jingle encrypted (XEP-0396), else of the first that
// takes them at all, "" if none does; direct is whether it takes them
// over a data channel (XEP-0343).
func (s *accountSession) fileTransferDevice(ctx context.Context, client *xmpp.Client, peer string) (device string, encrypted, direct bool) {
	ctx, cancel := context.WithTimeout(ctx, featuresTimeout)
	defer cancel()
	for _, res := range s.onlineResources(peer) {
		full := peer + "/" + res
		features, err := client.Features(ctx, full)
		if err != nil {
			slog.Debug("asking a device its features", "jid", full, "err", err)
			continue
		}
		if !receivesFiles(features) {
			continue
		}
		dc := hasFeatures(features, xmpp.DataChannelFeatures)
		if hasFeatures(features, xmpp.JETFeatures) {
			return full, true, dc
		}
		if device == "" {
			device, direct = full, dc
		}
	}
	return device, false, direct
}

// hasFeatures is whether features has every one of want.
func hasFeatures(features, want []string) bool {
	return !slices.ContainsFunc(want, func(f string) bool { return !slices.Contains(features, f) })
}

// errNoFileDevice is why a file can't be sent directly.
var errNoFileDevice = errors.New("none of their devices online takes files sent directly")

// SendFileDirect offers path to "to" over Jingle, once they accept it; its
// message in the chat follows the transfer. Its bytestream is encrypted
// end to end (XEP-0391, XEP-0396), or plain only when plain is set: when
// it can't be encrypted and plain isn't, nothing is sent and unencrypted
// says why.
func (a *adapter) SendFileDirect(accountIdx int, to, path string, plain bool) (unencrypted string, err error) {
	s, client, err := a.online(accountIdx)
	if err != nil {
		return "", err
	}
	return s.sendFileDirect(context.Background(), a.srv, accountIdx, client, to, path, plain)
}

func (s *accountSession) sendFileDirect(ctx context.Context, srv *ipc.Server, accountIdx int, client *xmpp.Client, to, path string, plain bool) (unencrypted string, err error) {
	f, err := openOutgoing(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	device, jet, direct := s.fileTransferDevice(ctx, client, to)
	if device == "" {
		return "", errNoFileDevice
	}
	var key *transportKey
	if !plain {
		if !jet {
			return "None of their devices online takes files encrypted.", nil
		}
		if key, unencrypted = s.newTransportKey(ctx, to); key == nil {
			return unencrypted, nil
		}
	}
	h := xmpp.NewFileHash()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}

	name := f.name
	var date string
	if !f.modTime.IsZero() {
		date = f.modTime.UTC().Format(time.RFC3339)
	}
	mediaType := mime.TypeByExtension(filepath.Ext(name))
	if i := strings.IndexByte(mediaType, ';'); i >= 0 {
		mediaType = mediaType[:i]
	}
	sid := newTransferSID()
	t := &fileTransfer{
		srv: srv, accountIdx: accountIdx, sess: s, client: client,
		sid: sid, peer: to, remoteJID: device, msgID: fileMessageID(sid),
		offer: xmpp.JingleContent{
			Creator: "initiator", Name: fileOfferName, Senders: "initiator",
			FileTransfer: &xmpp.FileTransferDescription{File: xmpp.JingleFile{
				Date:      date,
				MediaType: mediaType,
				Name:      name,
				Size:      f.size,
				Hashes:    []xmpp.Hash{xmpp.FileHash(h)},
			}},
		},
		checksum: make(chan []xmpp.Hash, 1), ended: make(chan struct{}),
		state: "offered", path: path,
		ibb: xmpp.IBBTransport{BlockSize: xmpp.IBBBlockSize, SID: newTransferSID()},
	}
	if key != nil {
		t.key, t.iv = key.key, key.iv
		t.offer.Security = xmpp.NewOmemoSecurity(fileOfferName, key.enc)
	}
	id, err := s.db.InsertFileTransfer(ctx, storage.InsertFileTransferParams{
		AccountJid:    s.account.JID,
		Sent:          true,
		RosterJid:     nullString(to),
		IDAttr:        nullString(t.msgID),
		FileName:      nullString(name),
		FileSize:      sql.NullInt64{Int64: f.size, Valid: true},
		FileState:     nullString(t.state),
		FilePath:      nullString(path),
		FileEncrypted: key != nil,
	})
	if err != nil {
		return "", err
	}
	t.rowID = id
	s.transfers.Store(sid, t)

	offer := t.offer
	if direct {
		if offer.Transport, err = t.offerDataChannel(ctx); err != nil {
			slog.Info("file transfer: offering an in-band bytestream, no data channel", "sid", sid, "err", err)
		}
	}
	if offer.Transport == nil {
		ibb := t.ibb
		offer.IBB = &ibb
	}
	if err := client.SendSessionInitiate(ctx, device, xmpp.JingleIQ{SID: sid, Contents: []xmpp.JingleContent{offer}}); err != nil {
		t.forget()
		t.setState("failed", err.Error(), "")
		return "", err
	}
	if t.p2p != nil {
		t.p2p.sentTransport()
	}
	slog.Info("file offered", "sid", sid, "to", device, "size", f.size, "encrypted", key != nil, "direct", t.p2p != nil)
	broadcast(srv, ui.IncomingMessageMsg{AccountIdx: accountIdx, From: to, Message: ui.Message{
		ID: t.msgID, StoreID: id, Author: "me", IsMe: true, SentAt: time.Now(),
		File: &ui.FileTransferInfo{Name: name, Size: f.size, State: t.state, Encrypted: key != nil},
	}})
	f.noticeMetadataKept(srv)
	return "", nil
}

// transportKey is a file's transport key and IV, and the key transport
// carrying them to the peer.
type transportKey struct {
	key, iv []byte
	enc     *xmpp.OmemoEncryptedElemV1
}

// newTransportKey is a fresh transport key for a file to peer, encrypted
// to each of their legacy OMEMO devices (XEP-0396 §3), or nil and why
// there's none.
func (s *accountSession) newTransportKey(ctx context.Context, peer string) (*transportKey, string) {
	mgr := s.omemoV1()
	if mgr == nil {
		return nil, "OMEMO isn't ready."
	}
	// The device taking it must have the key: their device list as it is
	// now, not as last heard.
	if err := mgr.SyncDevices(ctx, peer); err != nil {
		slog.Debug("refetching a device list for a file's transport key", "jid", peer, "err", err)
	}
	enc, key, devErrs, err := mgr.EncryptTransportKey(ctx, peer)
	if err != nil {
		slog.Info("encrypting a file's transport key", "to", peer, "err", err, "device_errors", devErrs)
		if allUntrusted(devErrs) {
			return nil, "None of their OMEMO devices is trusted."
		}
		return nil, "Their OMEMO devices can't be encrypted to."
	}
	return &transportKey{key: key, iv: enc.IV, enc: xmpp.EncodeOmemoMessageV1(enc)}, ""
}

// sentWait is how long a file sent waits for the receiver to end the
// session, as it should once the file is whole (XEP-0234 §6.6), before
// ending it itself.
const sentWait = 30 * time.Second

// startSending sends the file once the peer accepted it.
func (t *fileTransfer) startSending(accept xmpp.JingleIQ) {
	t.mu.Lock()
	p := t.p2p
	t.mu.Unlock()
	if p != nil {
		if len(accept.Contents) == 1 && accept.Contents[0].Transport != nil {
			if err := p.accepted(accept.Contents[0].Transport); err != nil {
				// Not opening, it's replaced by an in-band bytestream.
				slog.Info("file transfer: data channel's answer refused", "sid", t.sid, "err", err)
				p.close()
			}
		} else {
			// Accepted over an in-band bytestream after all.
			t.mu.Lock()
			t.p2p = nil
			t.mu.Unlock()
			p.close()
		}
	}
	var ibb xmpp.IBBTransport
	t.mu.Lock()
	ibb = t.ibb
	if len(accept.Contents) == 1 && accept.Contents[0].IBB != nil {
		if b := accept.Contents[0].IBB.BlockSize; b > 0 && b < ibb.BlockSize {
			ibb.BlockSize = b
		}
		if sid := accept.Contents[0].IBB.SID; sid != "" {
			ibb.SID = sid
		}
	}
	t.ibb = ibb
	ctx, stop := context.WithCancel(context.Background())
	t.stop = stop
	t.mu.Unlock()
	t.setState("sending", "", "")
	go recoverAndLog(t.sess.account.JID, "file transfer", func() { t.send(ctx, ibb) })
}

// send sends the file over ibb, and settles the transfer.
func (t *fileTransfer) send(ctx context.Context, ibb xmpp.IBBTransport) {
	defer broadcast(t.srv, ui.FileTransferDoneMsg{ID: t.msgID})
	defer t.forget()
	f, err := openOutgoing(t.destPath())
	if err == nil && f.size != t.offer.FileTransfer.File.Size {
		f.Close()
		err = errors.New("the file changed since it was offered")
	}
	if err == nil {
		var r io.Reader = f
		size := t.offer.FileTransfer.File.Size
		if t.key != nil {
			r, err = aesgcm.NewSealReader(t.key, t.iv, f)
			size += aesgcm.TagSize
		}
		t.mu.Lock()
		p := t.p2p
		t.mu.Unlock()
		switch {
		case err != nil:
		case p != nil:
			err = t.sendP2P(ctx, p, r, t.progress("sending "+t.name(), size))
		default:
			t.setRoute(ui.RouteInBand)
			err = t.client.SendIBB(ctx, t.remoteJID, ibb.SID, ibb.BlockSize, r, t.progress("sending "+t.name(), size))
		}
		f.Close()
	}
	if err == nil {
		select {
		case <-t.ended:
		case <-time.After(sentWait):
			t.terminate(xmpp.ReasonSuccess, "")
		}
	}
	t.mu.Lock()
	peerEnd := t.peerEnd
	t.mu.Unlock()
	if peerEnd != nil && peerEnd.Condition == xmpp.ReasonSuccess {
		// Theirs whole, even if the last acknowledgements didn't make it.
		err = nil
	} else if err == nil && peerEnd != nil {
		err = errors.New(terminateReason(peerEnd))
	}
	if err != nil {
		slog.Info("file not sent", "sid", t.sid, "err", err)
		t.settleFailure(err)
		return
	}
	slog.Info("file sent", "sid", t.sid)
	t.setState("sent", "", "")
}
