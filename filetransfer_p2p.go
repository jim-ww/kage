package main

// A file's data channel (XEP-0343): offered first to a device taking
// files over one, given up for an in-band bytestream by transport-replace
// (XEP-0166 §7.2.15) if it doesn't open, never once bytes may have gone
// over it.

import (
	"context"
	"io"
	"log/slog"
	"time"

	"github.com/jim-ww/kage/crypto/aesgcm"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
)

// maxEarlyCandidates is how many of the sender's candidates are held
// until the file is accepted.
const maxEarlyCandidates = 64

// newPeer is a data channel end for the transfer, its candidates
// trickled to the peer; an error, for the file to go in-band, if they
// aren't to learn our address and there's no relay.
func (t *fileTransfer) newPeer(ctx context.Context) (*dataChannelPeer, error) {
	if !t.sess.relayOnly(t.peer) {
		return newDataChannelPeer(iceServersOf(ctx, t.client, "file transfer", t.sid), false, t.trickle)
	}
	servers, err := relayServersOf(ctx, t.client, "file transfer", t.sid)
	if err != nil {
		return nil, err
	}
	return newDataChannelPeer(servers, true, t.trickle)
}

// offerDataChannel is the transport offering the file over a data channel.
func (t *fileTransfer) offerDataChannel(ctx context.Context) (*xmpp.ICEUDPTransport, error) {
	p, err := t.newPeer(ctx)
	if err != nil {
		return nil, err
	}
	tr, err := p.offer(t.offer.Name)
	if err != nil {
		p.close()
		return nil, err
	}
	t.mu.Lock()
	t.p2p = p
	t.mu.Unlock()
	return tr, nil
}

// answerDataChannel is the transport accepting the file offered over a
// data channel, read off it once it opens, until ctx ends.
func (t *fileTransfer) answerDataChannel(sendCtx, ctx context.Context) (*xmpp.ICEUDPTransport, error) {
	p, err := t.newPeer(sendCtx)
	if err != nil {
		return nil, err
	}
	t.mu.Lock()
	t.p2p = p
	early := t.early
	t.early = nil
	t.mu.Unlock()
	tr, err := p.answer(t.offer.Name, t.offer.Transport, early)
	if err != nil {
		t.mu.Lock()
		t.p2p = nil
		t.mu.Unlock()
		p.close()
		return nil, err
	}
	done := make(chan error, 1)
	t.mu.Lock()
	t.done, t.replaced = done, make(chan struct{})
	w := t.w
	t.mu.Unlock()
	go recoverAndLog(t.sess.account.JID, "file transfer", func() { t.receiveP2P(ctx, p, w, done) })
	return tr, nil
}

// trickle sends one of our candidates.
func (t *fileTransfer) trickle(tr *xmpp.ICEUDPTransport) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	t.mu.Lock()
	client := t.client
	t.mu.Unlock()
	if err := client.SendTransportInfo(ctx, t.remoteJID, t.sid, xmpp.JingleContent{Creator: t.offer.Creator, Name: t.offer.Name, Transport: tr}); err != nil {
		slog.Debug("trickling a file's candidate", "sid", t.sid, "err", err)
	}
}

// remoteCandidates takes candidates the peer trickled: held, before the
// file offered is accepted.
func (t *fileTransfer) remoteCandidates(cands []xmpp.ICECandidate) {
	t.mu.Lock()
	p := t.p2p
	if p == nil {
		if t.incoming && t.state == "offered" && t.offer.Transport != nil {
			t.early = append(t.early, cands...)[:min(len(t.early)+len(cands), maxEarlyCandidates)]
		}
		t.mu.Unlock()
		return
	}
	t.mu.Unlock()
	p.addRemote(cands)
}

// expectedBytes is how many bytes the file's bytestream carries, 0 if
// that's unknown.
func (t *fileTransfer) expectedBytes() int64 {
	n := t.offer.FileTransfer.File.Size
	if n > 0 && t.key != nil {
		n += aesgcm.TagSize
	}
	return n
}

// receiveP2P reads the file off p into w once its channel opens, its end
// on done. If it doesn't open, the sender may still ask for an in-band
// bytestream in its place: until replaceWait is up, that's left to them.
func (t *fileTransfer) receiveP2P(ctx context.Context, p *dataChannelPeer, w io.Writer, done chan<- error) {
	ch, err := p.channel(ctx, p2pConnectTimeout)
	t.mu.Lock()
	replaced := t.replaced
	select {
	case <-replaced:
		t.mu.Unlock()
		if err == nil {
			ch.rw.Close()
		}
		return
	default:
	}
	if err == nil {
		t.p2pOpen = true
	}
	t.mu.Unlock()
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		select {
		case <-replaced:
		case <-ctx.Done():
		case <-time.After(replaceWait):
			done <- err
		}
		return
	}
	route := p.route()
	t.setRoute(route)
	slog.Info("file transfer: receiving over a data channel", "sid", t.sid, "route", route)
	done <- p.receive(ch, w, t.expectedBytes())
}

// takeIBBReplace takes the sender's in-band bytestream in place of a data
// channel that didn't open, and whether it did.
func (t *fileTransfer) takeIBBReplace(ibb xmpp.IBBTransport) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.incoming || t.p2p == nil || t.p2pOpen || t.replaced == nil || t.state != "receiving" {
		return false
	}
	select {
	case <-t.replaced:
		return false // a second one
	default:
	}
	if ibb.BlockSize <= 0 {
		ibb.BlockSize = xmpp.IBBBlockSize
	}
	ibb.BlockSize = min(ibb.BlockSize, maxIBBBlockSize)
	t.ibb, t.route = ibb, ui.RouteInBand
	t.done = t.client.AcceptIBB(t.remoteJID, ibb.SID, ibb.BlockSize, t.w)
	close(t.replaced)
	go t.p2p.close()
	slog.Info("file transfer: receiving over an in-band bytestream instead of a data channel", "sid", t.sid)
	return true
}

// sendP2P sends what r has over p once its channel opens; if it doesn't,
// over an in-band bytestream asked for in its place.
func (t *fileTransfer) sendP2P(ctx context.Context, p *dataChannelPeer, r io.Reader, progress func(int64)) error {
	ch, err := p.channel(ctx, p2pConnectTimeout)
	if err == nil {
		t.mu.Lock()
		t.p2pOpen = true
		t.mu.Unlock()
		route := p.route()
		t.setRoute(route)
		slog.Info("file transfer: sending over a data channel", "sid", t.sid, "route", route)
		return p.send(ctx, ch, r, progress)
	}
	if ctx.Err() != nil {
		return err
	}
	p.close()
	slog.Info("file transfer: no data channel, asking for an in-band bytestream", "sid", t.sid, "err", err)
	ibb, err := t.replaceWithIBB(ctx)
	if err != nil {
		return err
	}
	t.setRoute(ui.RouteInBand)
	return t.client.SendIBB(ctx, t.remoteJID, ibb.SID, ibb.BlockSize, r, progress)
}

// replaceWithIBB asks for an in-band bytestream in place of the data
// channel, and is it as the receiver took it.
func (t *fileTransfer) replaceWithIBB(ctx context.Context) (xmpp.IBBTransport, error) {
	ibb := xmpp.IBBTransport{BlockSize: xmpp.IBBBlockSize, SID: newTransferSID()}
	accepted := make(chan xmpp.IBBTransport, 1)
	t.mu.Lock()
	t.ibb, t.ibbAccepted = ibb, accepted
	t.mu.Unlock()
	if err := t.client.SendTransportReplace(ctx, t.remoteJID, t.sid, xmpp.JingleContent{Creator: t.offer.Creator, Name: t.offer.Name, IBB: &ibb}); err != nil {
		return ibb, err
	}
	select {
	case got := <-accepted:
		if got.BlockSize > 0 && got.BlockSize < ibb.BlockSize {
			ibb.BlockSize = got.BlockSize
		}
		return ibb, nil
	case <-ctx.Done():
		return ibb, ctx.Err()
	case <-time.After(replaceWait):
		return ibb, errNoDirectConnection
	}
}
