package main

// A file's WebRTC data channel (XEP-0343): one reliable, ordered channel
// over SCTP, DTLS and ICE, through STUN/TURN as calls are (XEP-0215), its
// Jingle transport an ICE-UDP one (XEP-0176) with an <sctpmap/>.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
	"github.com/pion/ice/v4"
	"github.com/pion/webrtc/v4"
)

const (
	// dataChannelChunk is what each message carries: 16 KiB, what every
	// WebRTC implementation takes.
	dataChannelChunk = 16 << 10
	// dataChannelMaxMessage is the biggest message taken.
	dataChannelMaxMessage = 256 << 10
	// dataChannelHighWater is how much may wait unacknowledged before
	// sending pauses.
	dataChannelHighWater = 1 << 20
)

var (
	errNoDirectConnection   = errors.New("couldn't connect directly")
	errDirectConnectionLost = errors.New("the direct connection was lost")
)

// dataChannelPeer is one end of a file's data channel. Its transport
// carries the candidates gathered within gatherWait, and later ones
// trickle once it's sent (sentTransport); the peer's are held until its
// transport is here.
type dataChannelPeer struct {
	pc      *webrtc.PeerConnection
	trickle func(*xmpp.ICEUDPTransport)
	opened  chan openChannel
	failed  chan struct{}
	once    sync.Once

	mu        sync.Mutex
	mid       string // our m-line's
	ufrag     string // our ICE credentials, trickled candidates' too
	pwd       string
	sent      bool // our transport is sent: candidates go as they come
	local     []xmpp.ICECandidate
	remoteSet bool
	remote    []xmpp.ICECandidate
}

// openChannel is a data channel open, detached for reads and writes.
type openChannel struct {
	dc *webrtc.DataChannel
	rw io.ReadWriteCloser
}

// newDataChannelPeer is a data channel's end, gathering its candidates
// by path and handing each to trickle, in a transport of its own, once its
// transport is sent.
func newDataChannelPeer(path icePath, trickle func(*xmpp.ICEUDPTransport)) (*dataChannelPeer, error) {
	var se webrtc.SettingEngine
	se.DetachDataChannels()
	se.SetSCTPMaxMessageSize(dataChannelMaxMessage)
	config := webrtc.Configuration{ICEServers: path.servers}
	if path.dialer != nil {
		se.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
		se.SetICEProxyDialer(path.dialer)
	}
	if path.relayed {
		config.ICETransportPolicy = webrtc.ICETransportPolicyRelay
	}
	pc, err := webrtc.NewAPI(webrtc.WithSettingEngine(se)).NewPeerConnection(config)
	if err != nil {
		return nil, fmt.Errorf("creating peer connection: %w", err)
	}
	p := &dataChannelPeer{pc: pc, trickle: trickle, opened: make(chan openChannel, 1), failed: make(chan struct{})}
	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil {
			return
		}
		cand := jingleCandidateFromICE(c)
		p.mu.Lock()
		if !p.sent {
			p.local = append(p.local, cand)
			p.mu.Unlock()
			return
		}
		p.mu.Unlock()
		p.trickleOne(cand)
	})
	pc.OnConnectionStateChange(func(s webrtc.PeerConnectionState) {
		if s == webrtc.PeerConnectionStateFailed || s == webrtc.PeerConnectionStateClosed {
			p.close()
		}
	})
	pc.OnDataChannel(p.watch)
	return p, nil
}

// watch hands dc over once it's open.
func (p *dataChannelPeer) watch(dc *webrtc.DataChannel) {
	dc.OnOpen(func() {
		rw, err := dc.Detach()
		if err != nil {
			p.close()
			return
		}
		select {
		case p.opened <- openChannel{dc: dc, rw: rw}:
		default:
			rw.Close() // a second channel: only the first is the file's
		}
	})
}

// offer opens a channel named label (the content's, XEP-0343 §3) and is
// our transport offering it.
func (p *dataChannelPeer) offer(label string) (*xmpp.ICEUDPTransport, error) {
	ordered := true
	dc, err := p.pc.CreateDataChannel(label, &webrtc.DataChannelInit{Ordered: &ordered})
	if err != nil {
		return nil, fmt.Errorf("creating data channel: %w", err)
	}
	p.watch(dc)
	offer, err := p.pc.CreateOffer(nil)
	if err != nil {
		return nil, fmt.Errorf("creating offer: %w", err)
	}
	if err := p.pc.SetLocalDescription(offer); err != nil {
		return nil, fmt.Errorf("setting offer: %w", err)
	}
	mid, tr, err := dataChannelTransportFromSDP(offer)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	p.mid, p.ufrag, p.pwd = mid, tr.Ufrag, tr.Pwd
	p.mu.Unlock()
	p.withGathered(tr)
	return tr, nil
}

// withGathered puts the candidates gathered within gatherWait in tr: in
// the session's own offer or answer, not trickled where the peer may
// not have taken the session yet (XEP-0176 §5.1).
func (p *dataChannelPeer) withGathered(tr *xmpp.ICEUDPTransport) {
	timer := time.NewTimer(gatherWait)
	defer timer.Stop()
	select {
	case <-webrtc.GatheringCompletePromise(p.pc):
	case <-timer.C:
	}
	p.mu.Lock()
	tr.Candidates, p.local = p.local, nil
	p.mu.Unlock()
}

// answer takes the peer's transport offered, as content name, with the
// candidates trickled before it was taken, and is ours answering it.
func (p *dataChannelPeer) answer(name string, offered *xmpp.ICEUDPTransport, early []xmpp.ICECandidate) (*xmpp.ICEUDPTransport, error) {
	p.mu.Lock()
	p.mid = name
	p.mu.Unlock()
	desc, err := sdpFromDataChannelTransport(name, offered, webrtc.SDPTypeOffer)
	if err != nil {
		return nil, err
	}
	if err := p.pc.SetRemoteDescription(desc); err != nil {
		return nil, fmt.Errorf("setting offer: %w", err)
	}
	p.remoteDescribed(early)
	answer, err := p.pc.CreateAnswer(nil)
	if err != nil {
		return nil, fmt.Errorf("creating answer: %w", err)
	}
	if err := p.pc.SetLocalDescription(answer); err != nil {
		return nil, fmt.Errorf("setting answer: %w", err)
	}
	_, tr, err := dataChannelTransportFromSDP(answer)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	p.ufrag, p.pwd = tr.Ufrag, tr.Pwd
	p.mu.Unlock()
	p.withGathered(tr)
	return tr, nil
}

// accepted takes the peer's transport answering ours.
func (p *dataChannelPeer) accepted(answer *xmpp.ICEUDPTransport) error {
	p.mu.Lock()
	mid := p.mid
	p.mu.Unlock()
	desc, err := sdpFromDataChannelTransport(mid, answer, webrtc.SDPTypeAnswer)
	if err != nil {
		return err
	}
	if err := p.pc.SetRemoteDescription(desc); err != nil {
		return fmt.Errorf("setting answer: %w", err)
	}
	p.remoteDescribed(nil)
	return nil
}

// remoteDescribed adds the candidates held, and early, now the peer's
// transport is taken.
func (p *dataChannelPeer) remoteDescribed(early []xmpp.ICECandidate) {
	p.mu.Lock()
	p.remoteSet = true
	cands := append(p.remote, early...)
	p.remote = nil
	p.mu.Unlock()
	p.addRemote(cands)
}

// addRemote adds candidates the peer trickled.
func (p *dataChannelPeer) addRemote(cands []xmpp.ICECandidate) {
	p.mu.Lock()
	if !p.remoteSet {
		p.remote = append(p.remote, cands...)
		p.mu.Unlock()
		return
	}
	mid := p.mid
	p.mu.Unlock()
	for _, c := range cands {
		if err := p.pc.AddICECandidate(iceCandidateInit(c, mid)); err != nil {
			continue // one unusable candidate doesn't stop the rest
		}
	}
}

// sentTransport trickles the candidates gathered so far, our transport
// being sent, and every later one as it comes.
func (p *dataChannelPeer) sentTransport() {
	p.mu.Lock()
	p.sent = true
	cands := p.local
	p.local = nil
	p.mu.Unlock()
	for _, c := range cands {
		p.trickleOne(c)
	}
}

// trickleOne trickles c, in a transport with our credentials.
func (p *dataChannelPeer) trickleOne(c xmpp.ICECandidate) {
	p.mu.Lock()
	tr := &xmpp.ICEUDPTransport{Ufrag: p.ufrag, Pwd: p.pwd, Candidates: []xmpp.ICECandidate{c}}
	p.mu.Unlock()
	p.trickle(tr)
}

// channel waits up to timeout for the data channel to open.
func (p *dataChannelPeer) channel(ctx context.Context, timeout time.Duration) (openChannel, error) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case ch := <-p.opened:
		return ch, nil
	case <-p.failed:
	case <-timer.C:
	case <-ctx.Done():
		return openChannel{}, ctx.Err()
	}
	return openChannel{}, errNoDirectConnection
}

// send sends what r has over ch, reporting the bytes sent to progress,
// pausing while too much is unacknowledged.
func (p *dataChannelPeer) send(ctx context.Context, ch openChannel, r io.Reader, progress func(int64)) error {
	low := make(chan struct{}, 1)
	ch.dc.SetBufferedAmountLowThreshold(dataChannelHighWater / 2)
	ch.dc.OnBufferedAmountLow(func() {
		select {
		case low <- struct{}{}:
		default:
		}
	})
	buf := make([]byte, dataChannelChunk)
	var sent int64
	for {
		n, err := io.ReadFull(r, buf)
		if n > 0 {
			if _, werr := ch.rw.Write(buf[:n]); werr != nil {
				return p.lost(werr)
			}
			sent += int64(n)
			if progress != nil {
				progress(sent)
			}
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return nil
		}
		if err != nil {
			return err
		}
		for ch.dc.BufferedAmount() > dataChannelHighWater {
			select {
			case <-low:
			case <-p.failed:
				return errDirectConnectionLost
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
}

// receive writes what comes over ch to w: expected bytes, or with that
// unknown (0), all until the channel closes.
func (p *dataChannelPeer) receive(ch openChannel, w io.Writer, expected int64) error {
	buf := make([]byte, dataChannelMaxMessage)
	var got int64
	for expected <= 0 || got < expected {
		n, err := ch.rw.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return werr
			}
			got += int64(n)
		}
		if err == io.EOF && expected <= 0 {
			return nil
		}
		if err != nil {
			return p.lost(err)
		}
	}
	return nil
}

// route is how the connection goes: through a TURN server if either
// end of the candidate pair in use is a relay, else directly.
func (p *dataChannelPeer) route() string {
	pair, err := p.pc.SCTP().Transport().ICETransport().GetSelectedCandidatePair()
	if err == nil && pair != nil && (pair.Local.Typ == webrtc.ICECandidateTypeRelay || pair.Remote.Typ == webrtc.ICECandidateTypeRelay) {
		return ui.RouteRelayed
	}
	return ui.RouteDirect
}

// lost is the error a channel's read or write failing with err is: the
// connection lost, if it is.
func (p *dataChannelPeer) lost(err error) error {
	select {
	case <-p.failed:
		return errDirectConnectionLost
	default:
	}
	if errors.Is(err, io.EOF) {
		return errDirectConnectionLost
	}
	return err
}

// close ends the connection.
func (p *dataChannelPeer) close() {
	p.once.Do(func() {
		close(p.failed)
		// Not from the callback that may be calling it: Close waits for it.
		go p.pc.Close()
	})
}
