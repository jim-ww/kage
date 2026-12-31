package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jim-ww/kage/call"
	"github.com/jim-ww/kage/ipc"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media/samplebuilder"
)

// recoverAndLog runs f, logging a panic instead of crashing the daemon: it's
// the only panic boundary of the detached call and auto-download
// goroutines. what names the goroutine in the log.
func recoverAndLog(sid, what string, f func()) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("panic in background goroutine", "sid", sid, "what", what, "panic", r, "stack", string(debug.Stack()))
		}
	}()
	f()
}

// callState is the lifecycle of an account's one call. No call waiting or
// hold.
type callState int

const (
	callIdle          callState = iota
	callPreparing               // outgoing: nothing sent yet, see place
	callProposing               // outgoing: XEP-0353 propose sent, nothing back yet
	callRingingRemote           // outgoing: peer's device is alerting them
	callRingingLocal            // incoming: we're alerting the user, awaiting CallAnswer/CallReject
	callNegotiating             // either direction: Jingle IQ/ICE exchange under way
	callConnected               // media flowing
	callEnded
)

func (s callState) String() string {
	switch s {
	case callPreparing, callProposing: // the same to the user
		return "proposing"
	case callRingingRemote:
		return "ringing-remote"
	case callRingingLocal:
		return "ringing-local"
	case callNegotiating:
		return "negotiating"
	case callConnected:
		return "connected"
	case callEnded:
		return "ended"
	default:
		return "idle"
	}
}

// conn is the client c's signalling goes through: its account's current one,
// as the connection may have been replaced since the call began. Only under
// the same address, the peer knowing the session by it (XEP-0166 §7.1).
func (c *callSession) conn() *xmpp.Client {
	if c.sess != nil {
		if now := c.sess.openClient(); now != nil && (c.client == nil || now.JID.Equal(c.client.JID)) {
			return now
		}
	}
	return c.client
}

// callSession is one call: its Jingle signaling state and media pipeline
// (pion peer connection, mic and speaker, Opus).
type callSession struct {
	srv        *ipc.Server
	accountIdx int
	sess       *accountSession
	client     *xmpp.Client // the one the call began on, see conn

	// peer is the contact's bare JID; remoteJID the full JID every Jingle IQ
	// goes to, learned from the peer's first directed stanza.
	peer      string
	remoteJID string
	sid       string
	incoming  bool

	// ringingFrom is every peer resource that sent <ringing/>: a <propose/>
	// rings all their devices, and a bare-JID <retract/> doesn't reach every
	// one on every server, so it's also sent to each of these. Guarded by mu.
	ringingFrom []string

	// peerMuted is set while the peer says it muted its audio (XEP-0167
	// <mute/>). Guarded by mu.
	peerMuted bool

	// held is set while the peer has the call on hold (XEP-0167 §8.2):
	// nothing is sent to it, what it sends still plays. Guarded by mu.
	held bool

	// plain is set for a call set up with Jingle alone, no XEP-0353 ring
	// first: what would be a propose's answer, retract or reject is a
	// Jingle one. pendingInitiate is such an incoming call's
	// session-initiate, accepted once answered. Set at creation.
	plain           bool
	pendingInitiate *xmpp.JingleIQ

	// relayed is set once the call goes through a relay only (see
	// relayOnly). Guarded by mu.
	relayed bool

	// quiet is set for a call replaced by another (see replaceCall): it
	// ends without a <finish/>, a log row or telling the TUI, which the
	// new call's state replaces. Guarded by mu.
	quiet bool

	// proceeded is set once the call got a XEP-0353 <proceed/> (sent or
	// received): its end is then told with a <finish/>. Guarded by mu.
	proceeded bool

	// session is set once there's a Jingle session to end: our
	// session-initiate sent, or the peer's acknowledged. terminated once a
	// session-terminate went either way, or the peer has no such session
	// any more. A session not terminated when the call ends is, by end
	// (XEP-0166 §6.7). Guarded by mu.
	session, terminated bool

	// initiated is set as our session-initiate is about to be sent: from
	// then on the peer's may cross it. Guarded by mu.
	initiated bool

	// lastHeard is when the peer device was last heard from, signalling or
	// media, in Unix nanoseconds (see heard).
	lastHeard atomic.Int64

	// placing is held while an outgoing call goes from callPreparing to its
	// first stanza sent, or is given up instead (see place, unplace). Taken
	// before mu.
	placing sync.Mutex

	mu    sync.Mutex
	state callState
	pc    *call.PeerConnection
	mic   *call.Mic
	spk   *call.Speaker
	enc   *call.Encoder
	// playout is the peer's audio on its way to spk: playRemote pushes
	// into it, spk pulls from it. It outlives a speaker switch.
	playout *call.Playout

	// micStop/micDone stop and await the current mic's pump goroutine (see
	// switchMic) - nil while there's no mic.
	micStop chan struct{}
	micDone chan struct{}

	// desktop captures other applications' audio, mixed into the mic, while
	// sharing the screen with desktop audio on (see syncDesktopAudio).
	desktop *call.DesktopAudio

	// contentName/ufrag/pwd identify our half of the ICE session, repeated on
	// every transport-info we trickle out.
	contentName string
	ufrag       string
	pwd         string

	// signalingReady is set once our session-initiate/-accept is sent; until
	// then local candidates queue in pendingLocal.
	signalingReady bool
	pendingLocal   []xmpp.ICECandidate

	// pendingRemote holds candidates that arrived by transport-info before we
	// had applied the peer's description - AddICECandidate rejects those.
	pendingRemote []xmpp.ICECandidate
	// remoteCandidates counts those of the peer's current credentials, see
	// maxRemoteCandidates.
	remoteCandidates int
	remoteSet        bool

	mediaStarted bool
	// connectedAt is when the call first connected, for its duration.
	connectedAt time.Time
	done        chan struct{}
	closeOnce   sync.Once

	// ICE restart (XEP-0176 §5.9), driven only by the initiator. restarting
	// keeps to one attempt at a time; disconnectTimer gives a Disconnected
	// state, often transient, iceDisconnectGrace to recover first.
	restarting      bool
	restartAttempts int
	disconnectTimer *time.Timer
	// recoveryTimer ends a call whose lost connection hasn't come back
	// within recoveryTimeout, see armRecoveryDeadline.
	recoveryTimer *time.Timer

	// muted drops captured mic frames. quality is the last sampled quality
	// bucket (see sampleQuality), "" until the first sample.
	muted         bool
	quality       string
	qualityTicker *time.Ticker
	qualityDone   chan struct{}

	// adapter steps the video quality sent to the link (see
	// sampleQuality); videoAdapter makes it. linkLossPct is the loss the
	// peer last reported, for pumpMic's encoder.
	adapter     *call.QualityAdapter
	linkLossPct atomic.Int32

	// sharing is set while we send our own video, captured by screenShare.
	// pendingShare is set from sending a content-add offering video until the
	// peer accepts it: capture only starts then (see applyContentAccept).
	// videoNegotiated is set once the peer accepted our video content: it
	// stays for the rest of the call, so sharing again just resumes sending
	// on it (see withdrawVideoShare).
	sharing         bool
	pendingShare    bool
	videoNegotiated bool
	// remoteGroup is the peer's XEP-0338 group of the session's contents,
	// nil if it sent none. Guarded by mu.
	remoteGroup *xmpp.JingleGroup

	// addedBy is the creator (XEP-0166: "initiator" or "responder") of
	// each content added to the session by content-add, by name; the ones
	// from session-initiate, not in it, are the initiator's. Guarded by mu.
	addedBy map[string]string

	// pendingShareContent is the content our pending content-add offered,
	// for applyContentReject to settle our offer with.
	pendingShareContent xmpp.JingleContent
	// videoUseCamera is the source startVideoShare was asked for, the camera
	// or the screen, for beginScreenShareCapture.
	videoUseCamera bool
	videoSource    call.VideoSource

	// remoteVideo is set while the peer streams video to us. viewerDismissed
	// is set when its window is closed by hand: the track is still drained,
	// but no window reopens until reopenRemoteVideo.
	remoteVideo     bool
	viewerDismissed bool

	// remoteVideoTrack is the incoming video track playRemoteVideo reads, for
	// reopenRemoteVideo to ask a keyframe on.
	remoteVideoTrack *webrtc.TrackRemote

	// remoteVideoViewer is the window showing the peer's video, for
	// applyContentRemove to close: once the content is withdrawn no frame
	// arrives that would make the read loop notice.
	remoteVideoViewer *call.ScreenViewer

	// The two ends' DTLS-SRTP fingerprints (XEP-0320), the short
	// authentication string from both, and whether the peer's differs from
	// the one pinned before - against a signaling server swapping them to
	// intercept the call (see call_fingerprint.go). Set once negotiated.
	localFingerprint   string
	remoteFingerprint  string
	fingerprintSAS     string
	fingerprintChanged bool

	// videoOffered is set if our session-initiate offered video.
	videoOffered bool

	// autoStartVideo makes onConnectionState start our video once the call
	// connects - a call started as a video call.
	autoStartVideo          bool
	autoStartVideoUseCamera bool

	// remoteContents is every Jingle content the peer described so far. A
	// content-add carries only the new one, so it's merged onto these into a
	// full SDP: a partial one reads as the others removed.
	remoteContents []xmpp.JingleContent

	// ring is the ringback or ringtone while the call rings.
	ring *call.RingTone
}

// Ringback (outgoing) and ringtone (incoming) sound different: each a
// two-note chord, the ringtone in a double pulse.
var (
	ringbackFreqsHz = []float64{480, 600}
	ringbackPattern = []time.Duration{time.Second, 3 * time.Second}

	ringtoneFreqsHz = []float64{523.25, 659.25} // C5 + E5
	ringtonePattern = []time.Duration{
		400 * time.Millisecond, 200 * time.Millisecond,
		400 * time.Millisecond, 1800 * time.Millisecond,
	}
)

// startRing plays a tone pattern, if none is playing, on its own speaker
// (see call.RingTone).
func (c *callSession) startRing(freqsHz []float64, pattern []time.Duration) {
	c.mu.Lock()
	if c.ring != nil {
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()

	_, output := currentAudioDevices()
	r, err := call.NewRingTone(output, freqsHz, pattern)
	if err != nil {
		slog.Warn("starting ring tone", "sid", c.sid, "err", err)
		return
	}

	c.mu.Lock()
	if c.ring != nil || c.state == callEnded {
		c.mu.Unlock()
		r.Stop()
		return
	}
	c.ring = r
	c.mu.Unlock()
}

// stopRing halts the ring tone, if one is playing - called on every
// transition out of the ringing states (answered, negotiating, ended).
func (c *callSession) stopRing() {
	c.mu.Lock()
	r := c.ring
	c.ring = nil
	c.mu.Unlock()
	if r != nil {
		r.Stop()
	}
}

// qualitySampleInterval is how often a call's link is sampled (see
// sampleQuality).
const qualitySampleInterval = time.Second

// Packet loss and RTT limits of the "good" and "fair" call quality; past
// them it's "poor". Round numbers, not tuned.
const (
	qualityGoodLossPct = 2.0
	qualityGoodRTTMs   = 150.0
	qualityFairLossPct = 8.0
	qualityFairRTTMs   = 400.0
)

// linkQuality is the call quality s tells, "" with no word from the peer
// yet: poor while the link is congested, else by loss and round trip.
func linkQuality(s call.LinkStats) string {
	switch {
	case s.Feedback == call.LinkFeedbackNone:
		return ""
	case s.Congested:
		return "poor"
	}
	return qualityBucket(s.Loss*100, float64(s.RTT)/float64(time.Millisecond))
}

func qualityBucket(lossPct, rttMs float64) string {
	switch {
	case lossPct <= qualityGoodLossPct && rttMs <= qualityGoodRTTMs:
		return "good"
	case lossPct <= qualityFairLossPct && rttMs <= qualityFairRTTMs:
		return "fair"
	default:
		return "poor"
	}
}

// maxICERestarts bounds how many transport-replace attempts a call will make
// after PeerConnectionStateFailed before giving up and ending the call.
const maxICERestarts = 3

// iceDisconnectGrace is how long a Disconnected state may recover by itself
// before ICE is restarted.
const iceDisconnectGrace = 5 * time.Second

// --- accountSession call slot -------------------------------------------
//
// callMu guards only the pointer, each callSession's mu its state. Lock
// order is callMu, then callSession.mu.

func (s *accountSession) currentCall() *callSession {
	s.callMu.Lock()
	defer s.callMu.Unlock()
	return s.call
}

// clearCall drops c from the slot if it's still the current call.
func (s *accountSession) clearCall(c *callSession) {
	s.callMu.Lock()
	if s.call == c {
		s.call = nil
	}
	s.callMu.Unlock()
}

// --- outgoing -----------------------------------------------------------

// startCall places an outgoing call to "to" (bare or full JID), sending the
// XEP-0353 propose that makes the peer's devices ring. The Jingle IQ
// exchange only begins once one of them answers with <proceed/>.
func (s *accountSession) startCall(ctx context.Context, srv *ipc.Server, accountIdx int, to string) error {
	_, err := s.doStartCall(ctx, srv, accountIdx, to, false, false)
	return err
}

// startVideoCall is startCall, sending our camera or screen video from when
// the call connects.
func (s *accountSession) startVideoCall(ctx context.Context, srv *ipc.Server, accountIdx int, to string, useCamera bool) error {
	_, err := s.doStartCall(ctx, srv, accountIdx, to, true, useCamera)
	return err
}

func (s *accountSession) doStartCall(ctx context.Context, srv *ipc.Server, accountIdx int, to string, autoVideo, autoVideoUseCamera bool) (*callSession, error) {
	client, err := s.liveClient()
	if err != nil {
		return nil, err
	}

	s.callMu.Lock()
	if s.call != nil {
		s.callMu.Unlock()
		return nil, fmt.Errorf("a call is already in progress")
	}
	c := &callSession{
		srv: srv, accountIdx: accountIdx, sess: s, client: client,
		peer: bareJID(to), sid: callSID(), state: callPreparing,
		contentName: jingleContentName, done: make(chan struct{}),
		autoStartVideo: autoVideo, autoStartVideoUseCamera: autoVideoUseCamera,
	}
	s.call = c
	s.callMu.Unlock()

	if err := c.checkRelay(ctx); err != nil {
		if c.unplace() {
			c.end(ctx, "failed", err.Error())
		}
		return nil, err
	}
	// A peer with no XEP-0353 gets the session-initiate straight away, on
	// the one device that can take it.
	device := s.plainJingleDevice(ctx, client, c.peer)
	placed, err := c.place(device, func() error {
		if device != "" {
			return nil
		}
		return client.ProposeCall(ctx, c.peer, c.sid, autoVideo)
	})
	if !placed {
		return c, nil // hung up, or the peer's own call answered instead
	}
	if err == nil && device != "" {
		err = c.initiateSession(ctx)
	}
	if err != nil && c.currentState() != callEnded {
		c.end(ctx, "failed", err.Error())
		return nil, err
	}
	return c, nil
}

// place has the prepared call c go out by propose, to all the peer's
// devices, or with Jingle alone to device if there's one. It reports
// whether it did: not one that ended meanwhile, which the peer would take
// for a new call.
func (c *callSession) place(device string, propose func() error) (placed bool, err error) {
	c.placing.Lock()
	defer c.placing.Unlock()
	c.mu.Lock()
	placed = c.state == callPreparing
	if placed {
		c.state, c.plain, c.remoteJID = callProposing, device != "", device
	}
	c.mu.Unlock()
	if !placed {
		return false, nil
	}
	c.broadcastState(callProposing, "")
	c.watchSetup()
	return true, propose()
}

// unplace keeps a call still being prepared from going out, for the caller
// to end; false if it isn't, any propose of it being sent by now.
func (c *callSession) unplace() bool {
	c.placing.Lock()
	defer c.placing.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state != callPreparing {
		return false
	}
	c.state = callEnded
	return true
}

// featuresTimeout bounds asking a peer's device what it supports, as a
// call starts.
const featuresTimeout = 3 * time.Second

// plainJingleDevice is the full JID of the peer's device to call with
// Jingle alone: "" if any of their online devices does XEP-0353, which
// then rings them all, or none does calls at all (a propose still reaches
// devices offline now, through the archive).
func (s *accountSession) plainJingleDevice(ctx context.Context, client *xmpp.Client, peer string) string {
	resources := s.onlineResources(peer)
	if len(resources) == 0 {
		return ""
	}
	type result struct {
		full     string
		features []string
	}
	results := make(chan result, len(resources))
	ctx, cancel := context.WithTimeout(ctx, featuresTimeout)
	defer cancel()
	for _, res := range resources {
		full := peer + "/" + res
		go func() {
			features, err := client.Features(ctx, full)
			if err != nil {
				slog.Debug("asking a call peer's device its features", "jid", full, "err", err)
			}
			results <- result{full, features}
		}()
	}
	device := ""
	for range resources {
		r := <-results
		switch {
		case slices.Contains(r.features, xmpp.JingleMessageNS):
			return ""
		case device == "" && callsWithJingle(r.features):
			device = r.full
		}
	}
	return device
}

// callsWithJingle is whether features cover a kage call over Jingle alone:
// RTP audio over ICE-UDP, secured by DTLS-SRTP.
func callsWithJingle(features []string) bool {
	for _, f := range []string{"urn:xmpp:jingle:1", "urn:xmpp:jingle:apps:rtp:audio", "urn:xmpp:jingle:transports:ice-udp:1", "urn:xmpp:jingle:apps:dtls:0"} {
		if !slices.Contains(features, f) {
			return false
		}
	}
	return true
}

// --- TUI-driven transitions ---------------------------------------------

// answerCall accepts the ringing incoming call: XEP-0353 <proceed/> tells
// the caller to start the Jingle exchange with this device specifically;
// our other devices stop ringing on its carbon. <accept/> to our own bare
// JID does that for clients from before XEP-0353 dropped it.
func (s *accountSession) answerCall(ctx context.Context) error {
	c := s.currentCall()
	if c == nil {
		return fmt.Errorf("no incoming call")
	}
	// Still ringing if it can't be answered: declining it is up to the user.
	if err := c.checkRelay(ctx); err != nil {
		return err
	}
	c.mu.Lock()
	if !c.incoming || c.state != callRingingLocal {
		state := c.state
		c.mu.Unlock()
		return fmt.Errorf("call is not ringing (state %s)", state)
	}
	c.state = callNegotiating
	c.proceeded = !c.plain
	remote := c.remoteJID
	c.mu.Unlock()
	c.stopRing()

	if c.plain {
		c.broadcastState(callNegotiating, "")
		if err := c.acceptSession(ctx, *c.pendingInitiate); err != nil {
			c.fail(ctx, xmpp.ReasonFailedApplication, err.Error())
			return err
		}
		return nil
	}
	if err := c.conn().ProceedCall(ctx, remote, c.sid); err != nil {
		c.end(ctx, "failed", err.Error())
		return err
	}
	if err := c.conn().AcceptCall(ctx, c.conn().JID.Bare().String(), c.sid); err != nil {
		slog.Warn("notifying own devices of answered call", "sid", c.sid, "err", err)
	}
	c.broadcastState(callNegotiating, "")
	return nil
}

// declineReason is the reason a call is rejected with by hand.
var declineReason = xmpp.JingleReason{Condition: xmpp.ReasonDecline}

// rejectAndNotifyOwnDevices sends a XEP-0353 <reject/> to the caller, and to
// our own bare JID and each of our other resources (see ownResources) so
// they stop ringing: not every server fans a bare-JID message out to all.
func (c *callSession) rejectAndNotifyOwnDevices(ctx context.Context, remote string) {
	if c.plain {
		c.terminate(ctx, declineReason.Condition)
		return
	}
	if err := c.conn().RejectCall(ctx, remote, c.sid, declineReason); err != nil {
		slog.Warn("rejecting call", "sid", c.sid, "err", err)
	}
	bare := c.conn().JID.Bare().String()
	if err := c.conn().RejectCall(ctx, bare, c.sid, declineReason); err != nil {
		slog.Warn("notifying own devices of declined call", "sid", c.sid, "err", err)
	}
	ownResource := c.conn().JID.Resourcepart()
	all := c.sess.ownResources()
	slog.Debug("notifying own devices of decline", "sid", c.sid, "own_resource", ownResource, "known_resources", all)
	for _, res := range all {
		if res == ownResource || res == "" {
			continue
		}
		if err := c.conn().RejectCall(ctx, bare+"/"+res, c.sid, declineReason); err != nil {
			slog.Warn("notifying own device of declined call", "sid", c.sid, "resource", res, "err", err)
		}
	}
}

// retractFromAllRinging sends a XEP-0353 <retract/> to the peer's bare JID
// and to each resource that rang (see ringingFrom).
func (c *callSession) retractFromAllRinging(ctx context.Context) {
	reason := xmpp.JingleReason{Condition: xmpp.ReasonCancel}
	if c.plain {
		c.terminate(ctx, reason.Condition)
		return
	}
	if err := c.conn().RetractCall(ctx, c.peer, c.sid, reason); err != nil {
		slog.Warn("retracting call", "sid", c.sid, "err", err)
	}
	c.mu.Lock()
	ringingFrom := append([]string(nil), c.ringingFrom...)
	c.mu.Unlock()
	for _, full := range ringingFrom {
		if err := c.conn().RetractCall(ctx, full, c.sid, reason); err != nil {
			slog.Warn("retracting call to ringing resource", "sid", c.sid, "to", full, "err", err)
		}
	}
}

// hangupCall ends the current call from our side, using whichever of the two
// wire mechanisms applies: a XEP-0353 retract if the Jingle session never
// started, a session-terminate once it did.
func (s *accountSession) hangupCall(ctx context.Context) error {
	c := s.currentCall()
	if c == nil {
		return fmt.Errorf("no call in progress")
	}
	c.unplace()
	c.mu.Lock()
	state, remote := c.state, c.remoteJID
	c.mu.Unlock()

	switch state {
	case callProposing, callRingingRemote:
		c.retractFromAllRinging(ctx)
	case callRingingLocal:
		// Unanswered incoming call: no session yet, only the propose to
		// decline.
		c.rejectAndNotifyOwnDevices(ctx, remote)
	default:
		c.terminate(ctx, xmpp.ReasonSuccess)
	}
	c.end(ctx, "ended", "hung up")
	return nil
}

// peerWentOffline ends the call if fullJID, the peer device it's with (or
// their bare JID: every device), went unavailable: at once while ringing,
// a session only if nothing more is heard from it for offlineGrace.
func (s *accountSession) peerWentOffline(ctx context.Context, fullJID string) {
	c := s.currentCall()
	if c == nil {
		return
	}
	c.mu.Lock()
	// From the bare JID, it's every device of theirs (RFC 6121 §4.5.4).
	match := c.remoteJID != "" && (c.remoteJID == fullJID || bareJID(c.remoteJID) == fullJID)
	session := c.session
	c.mu.Unlock()
	if !match {
		return
	}
	slog.Debug("call peer went offline", "sid", c.sid, "peer", fullJID)
	if !session {
		c.end(ctx, "ended", "peer went offline")
		return
	}
	// A session ends only if the peer stays silent (XEP-0166 §6.7): its
	// presence may be all that went, its device still on the call.
	since := time.Now()
	time.AfterFunc(offlineGrace, func() {
		if c.heardSince(since) {
			slog.Debug("call peer still there after going offline", "sid", c.sid, "peer", fullJID)
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		c.terminate(ctx, xmpp.ReasonConnectivityError)
		c.end(ctx, "ended", "peer went offline")
	})
}

// offlineGrace is how long a call's session outlives its peer going
// unavailable with nothing more heard from it.
var offlineGrace = 10 * time.Second

// heard records something from the peer device: signalling or media.
func (c *callSession) heard() {
	c.lastHeard.Store(time.Now().UnixNano())
}

// heardSince reports whether the peer device was heard from after t, or
// still answers ICE's connectivity checks: a connection pion still holds
// connected.
func (c *callSession) heardSince(t time.Time) bool {
	if c.lastHeard.Load() > t.UnixNano() {
		return true
	}
	c.mu.Lock()
	pc := c.pc
	c.mu.Unlock()
	return pc != nil && pc.ConnectionState() == webrtc.PeerConnectionStateConnected
}

// rejectCall declines a ringing incoming call.
func (s *accountSession) rejectCall(ctx context.Context) error {
	c := s.currentCall()
	if c == nil {
		return fmt.Errorf("no call in progress")
	}
	c.unplace()
	c.mu.Lock()
	remote, state := c.remoteJID, c.state
	c.mu.Unlock()

	switch {
	case state == callRingingLocal:
		c.rejectAndNotifyOwnDevices(ctx, remote)
	case state == callProposing || state == callRingingRemote:
		// Our outgoing call, no session yet: retract, as hangupCall does.
		c.retractFromAllRinging(ctx)
	default:
		c.terminate(ctx, xmpp.ReasonDecline)
	}
	c.end(ctx, "ended", "declined")
	return nil
}

// muteCall sets or clears the local mic mute on the current call.
func (s *accountSession) muteCall(muted bool) error {
	c := s.currentCall()
	if c == nil {
		return fmt.Errorf("no call in progress")
	}
	c.setMuted(muted)
	return nil
}

// setScreenShare starts or stops sending our screen or camera video.
func (s *accountSession) setScreenShare(sharing, useCamera bool) error {
	c := s.currentCall()
	if c == nil {
		return fmt.Errorf("no call in progress")
	}
	if sharing {
		return c.startVideoShare(useCamera)
	}
	c.withdrawVideoShare(context.Background())
	return nil
}

// reopenVideo reopens the call's incoming video, see reopenRemoteVideo.
func (s *accountSession) reopenVideo() error {
	c := s.currentCall()
	if c == nil {
		return fmt.Errorf("no call in progress")
	}
	return c.reopenRemoteVideo()
}

// sendDTMF sends keypad tones on the connected call (XEP-0167 §12.1: RFC
// 4733 telephone events), in the background: each takes a quarter second.
func (s *accountSession) sendDTMF(digits string) error {
	c := s.currentCall()
	if c == nil {
		return fmt.Errorf("no call in progress")
	}
	digits = strings.ToUpper(strings.Join(strings.Fields(digits), ""))
	if !call.ValidDTMF(digits) {
		return fmt.Errorf("keypad tones are 0-9, *, # and A-D")
	}
	c.mu.Lock()
	pc, state := c.pc, c.state
	c.mu.Unlock()
	if pc == nil || state != callConnected {
		return fmt.Errorf("call isn't connected")
	}
	if !pc.HasDTMF() {
		return call.ErrNoDTMF
	}
	go recoverAndLog(c.sid, "sendDTMF", func() {
		if err := pc.SendDTMF(digits); err != nil {
			slog.Warn("sending keypad tones", "sid", c.sid, "err", err)
			c.broadcastNotice("keypad tones: " + err.Error())
		}
	})
	return nil
}

// --- incoming signaling -------------------------------------------------

// handleJingleMessage drives the XEP-0353 half of the flow: the ring-before-
// session exchange that happens over <message/> rather than IQs.
func (s *accountSession) handleJingleMessage(ctx context.Context, srv *ipc.Server, accountIdx int, ev xmpp.JingleMessageEvent) {
	if s.isRoom(bareJID(ev.From)) {
		// Someone in a room: there are no calls with those, and peers are told
		// apart by bare JID, which is the room's for all of them.
		slog.Debug("ignoring a call message from a room", "jid", s.account.JID, "from", ev.From, "action", ev.Action)
		return
	}
	if ev.Action == xmpp.JMIPropose {
		s.handlePropose(ctx, srv, accountIdx, ev)
		return
	}

	c := s.currentCall()
	if c == nil || c.sid != ev.SID || !c.jmiFromAllowed(ev) {
		return
	}

	switch ev.Action {
	case xmpp.JMIRinging:
		c.mu.Lock()
		// See ringingFrom.
		if len(c.ringingFrom) < maxRingingDevices && !slices.Contains(c.ringingFrom, ev.From) {
			c.ringingFrom = append(c.ringingFrom, ev.From)
		}
		c.mu.Unlock()
		c.ringingRemote()

	case xmpp.JMIProceed:
		// The callee picked a device; everything from here is addressed to
		// that full JID, and we're the Jingle initiator.
		// A callee gets the one another of its devices sent the caller as a
		// carbon (XEP-0353 §3.4): answered there.
		if c.incoming {
			c.endIfStillRinging(ctx, reasonAnsweredElsewhere)
			return
		}
		c.mu.Lock()
		if c.state != callProposing && c.state != callRingingRemote {
			c.mu.Unlock()
			return
		}
		c.remoteJID = ev.From
		c.state = callNegotiating
		c.proceeded = true
		c.mu.Unlock()
		c.stopRing()
		c.broadcastState(callNegotiating, "")
		if err := c.initiateSession(ctx); err != nil {
			slog.Warn("starting jingle session", "sid", c.sid, "err", err)
			c.end(ctx, "failed", err.Error())
		}

	case xmpp.JMIReject:
		// The caller ends on any <reject/>. A callee gets the one another of
		// its devices sent (see rejectAndNotifyOwnDevices), and ends only if
		// still ringing, not if this device answered.
		c.mu.Lock()
		stillRinging := c.incoming && c.state == callRingingLocal
		isCaller := !c.incoming
		c.mu.Unlock()
		reason := "declined"
		if isCaller && ev.Reason != nil && ev.Reason.Condition == xmpp.ReasonBusy {
			reason = reasonBusy
		}
		if isCaller || stillRinging {
			c.end(ctx, "ended", reason)
		}

	case xmpp.JMIRetract:
		c.end(ctx, "ended", "caller hung up")

	case xmpp.JMIFinish:
		// Normally after the session-terminate, when the call is gone
		// already; this ends one whose terminate got lost.
		c.markTerminated()
		c.end(ctx, "ended", terminateReason(ev.Reason))

	case xmpp.JMIAccept:
		// What XEP-0353 before 0.6 told our other devices with; we still
		// send it for them (see answerCall), and get our own back.
		c.endIfStillRinging(ctx, reasonAnsweredElsewhere)
	}
}

// reasonAnsweredElsewhere ends an incoming call another of our devices
// answered.
const reasonAnsweredElsewhere = "answered elsewhere"

// reasonBusy ends an outgoing call the callee rejected as busy.
const reasonBusy = "busy"

// ringingRemote moves an outgoing call the callee alerts to for: their
// XEP-0353 <ringing/>, or a XEP-0167 session-info one.
func (c *callSession) ringingRemote() {
	c.mu.Lock()
	wasProposing := !c.incoming && c.state == callProposing
	if wasProposing {
		c.state = callRingingRemote
	}
	c.mu.Unlock()
	if !wasProposing {
		return
	}
	c.startRing(ringbackFreqsHz, ringbackPattern)
	c.broadcastState(callRingingRemote, "")
}

// endIfStillRinging ends an incoming call that's still ringing here, for
// what another of our devices did with it. answerCall leaves
// callRingingLocal before sending anything, so this device's own answer
// coming back doesn't end it.
func (c *callSession) endIfStillRinging(ctx context.Context, reason string) {
	c.mu.Lock()
	stillRinging := c.incoming && c.state == callRingingLocal
	c.mu.Unlock()
	if stillRinging {
		c.end(ctx, "ended", reason)
	}
}

// jmiFromAllowed is whether ev, about c's session, may come from where it
// did. A caller hears only from the callee; a callee from the caller, and
// from its own account's other devices (their answers, as carbons).
func (c *callSession) jmiFromAllowed(ev xmpp.JingleMessageEvent) bool {
	fromPeer := strings.EqualFold(bareJID(ev.From), c.peer)
	fromOwn := strings.EqualFold(bareJID(ev.From), c.sess.account.JID)
	if !c.incoming {
		switch ev.Action {
		case xmpp.JMIRinging, xmpp.JMIProceed, xmpp.JMIReject, xmpp.JMIFinish:
			return fromPeer
		}
		return false
	}
	switch ev.Action {
	case xmpp.JMIRetract, xmpp.JMIFinish:
		return fromPeer
	case xmpp.JMIReject, xmpp.JMIAccept, xmpp.JMIProceed:
		return fromOwn
	}
	return false
}

// newIncomingCall makes ev's proposed call the account's current one, still
// ringing here; nil if another call already is.
func (s *accountSession) newIncomingCall(srv *ipc.Server, accountIdx int, client *xmpp.Client, ev xmpp.JingleMessageEvent) *callSession {
	c := &callSession{
		srv: srv, accountIdx: accountIdx, sess: s, client: client,
		peer: bareJID(ev.From), remoteJID: ev.From, sid: ev.SID, incoming: true,
		state: callRingingLocal, contentName: jingleContentName, done: make(chan struct{}),
	}
	s.callMu.Lock()
	defer s.callMu.Unlock()
	if s.call != nil {
		return nil
	}
	s.call = c
	return c
}

// proposeWins is whether a call proposed as ours (ourSID, from ourJID)
// stands over one proposed at the same time as theirs (XEP-0353 §4.1): the
// lower session ID by octets, or on a tie the lower JID.
func proposeWins(ourSID, ourJID, theirSID, theirJID string) bool {
	if ourSID != theirSID {
		return ourSID < theirSID
	}
	return ourJID < theirJID
}

// replaceCall settles a propose from the peer of the call in progress, cur
// (XEP-0353 §4). Two calls proposed at once leave the one of the lower
// session ID: ours stands and theirs is rejected, or ours is retracted and
// theirs answered. Ours not proposed yet just gives way. A propose while a
// call with them is under way means their side lost it: the old one is
// finished as moved to the new, which is answered. The user is calling this
// peer already, so the new call isn't rung but answered here. It reports
// whether ev was settled; if not, it's a second call, met as busy.
func (s *accountSession) replaceCall(ctx context.Context, srv *ipc.Server, accountIdx int, client *xmpp.Client, cur *callSession, ev xmpp.JingleMessageEvent) bool {
	if !strings.EqualFold(cur.peer, bareJID(ev.From)) {
		return false
	}
	unplaced := cur.unplace()
	cur.mu.Lock()
	state, proceeded, remote, calling := cur.state, cur.proceeded, cur.remoteJID, cur.callingLocked()
	cur.mu.Unlock()
	switch {
	case unplaced:
		slog.Info("answering the peer's call instead of placing ours", "sid", ev.SID, "ours", cur.sid)
		cur.endQuietly(ctx)
	case calling:
		if proposeWins(cur.sid, s.account.JID, ev.SID, bareJID(ev.From)) {
			slog.Info("call tie-break: ours stands", "sid", cur.sid, "theirs", ev.SID)
			if err := client.RejectCallTieBreak(ctx, ev.From, ev.SID); err != nil {
				slog.Warn("rejecting call on tie-break", "sid", ev.SID, "err", err)
			}
			return true
		}
		cur.giveWay(ctx, client, ev.SID)
	case proceeded && state != callEnded:
		slog.Info("call moved to a new session", "sid", cur.sid, "new", ev.SID)
		if err := client.FinishCallMigrated(ctx, remote, cur.sid, ev.SID); err != nil {
			slog.Warn("finishing replaced call", "sid", cur.sid, "err", err)
		}
		cur.endQuietly(ctx)
	default:
		return false
	}

	if c := s.newIncomingCall(srv, accountIdx, client, ev); c != nil {
		c.answerInPlaceOf(ctx, cur)
	}
	return true
}

// callingLocked is whether c is our call going out, not answered yet.
func (c *callSession) callingLocked() bool {
	return !c.incoming && !c.proceeded && (c.state == callProposing || c.state == callRingingRemote)
}

// giveWay ends c, our call going out, quietly for the peer's call theirs:
// what the peer has of it is taken back.
func (c *callSession) giveWay(ctx context.Context, client *xmpp.Client, theirs string) {
	slog.Info("call tie-break: theirs stands", "sid", theirs, "ours", c.sid)
	c.mu.Lock()
	plain, ringing := c.plain, append([]string{c.peer}, c.ringingFrom...)
	c.mu.Unlock()
	c.endQuietly(ctx)
	if plain {
		// After its end: a session-initiate still on its way is then
		// terminated by initiateSession.
		c.terminate(ctx, xmpp.ReasonCancel)
		return
	}
	for _, to := range ringing {
		if err := client.RetractCallTieBreak(ctx, to, c.sid); err != nil {
			slog.Warn("retracting call on tie-break", "sid", c.sid, "to", to, "err", err)
		}
	}
}

// answerInPlaceOf answers c, the peer's call that replaced old, which the
// user was in with them already.
func (c *callSession) answerInPlaceOf(ctx context.Context, old *callSession) {
	c.inherit(old)
	c.watchSetup()
	if err := c.sess.answerCall(ctx); err != nil {
		slog.Warn("answering the call that replaced ours", "sid", c.sid, "err", err)
	}
}

// standsOver is whether c, our session-initiate, stands over the peer's
// that crossed it, jingle: the lower session ID does (XEP-0166 §7.2.16).
// One not sent yet, or sent to another of their devices, crossed nothing.
func (c *callSession) standsOver(from string, jingle xmpp.JingleIQ) bool {
	if _, file := fileOffer(jingle); file || unsupportedSession(jingle) != "" || !c.jingleFromAllowed(from) {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.plain && c.initiated && c.callingLocked() && proposeWins(c.sid, c.sess.account.JID, jingle.SID, bareJID(from))
}

// yieldToPlain ends our call to the caller of ev, a session-initiate that
// came with no propose, for theirs to be answered: one being prepared, one
// proposed, which their device doesn't know of, or one whose own
// session-initiate loses to theirs. nil if there's none.
func (s *accountSession) yieldToPlain(ctx context.Context, client *xmpp.Client, ev xmpp.JingleEvent) *callSession {
	cur := s.currentCall()
	if cur == nil || !strings.EqualFold(cur.peer, bareJID(ev.From)) {
		return nil
	}
	if cur.unplace() {
		slog.Info("answering the peer's call instead of placing ours", "sid", ev.Jingle.SID, "ours", cur.sid)
		cur.endQuietly(ctx)
		return cur
	}
	cur.mu.Lock()
	calling := cur.callingLocked()
	cur.mu.Unlock()
	if !calling || cur.standsOver(ev.From, ev.Jingle) {
		return nil
	}
	cur.giveWay(ctx, client, ev.Jingle.SID)
	return cur
}

// inherit takes over what the user set on old, the call c replaces: it's
// answered without them, so a muted mic stays muted.
func (c *callSession) inherit(old *callSession) {
	old.mu.Lock()
	muted := old.muted
	old.mu.Unlock()
	c.mu.Lock()
	c.muted = muted
	c.mu.Unlock()
}

// firstWhileBusy is whether the call sid, missed as another is on, is new:
// its propose may come again, as a carbon or from the archive.
func (s *accountSession) firstWhileBusy(sid string) bool {
	s.callMu.Lock()
	defer s.callMu.Unlock()
	if slices.Contains(s.missedSIDs, sid) {
		return false
	}
	s.missedSIDs = append(s.missedSIDs, sid)
	if len(s.missedSIDs) > 32 {
		s.missedSIDs = s.missedSIDs[1:]
	}
	return true
}

// handlePropose surfaces an incoming call to the TUI. It never auto-answers:
// it only sends <ringing/> (so the caller sees us alerting), to a caller
// who sees our presence anyway, and waits for a CallAnswer/CallReject
// action.
func (s *accountSession) handlePropose(ctx context.Context, srv *ipc.Server, accountIdx int, ev xmpp.JingleMessageEvent) {
	from := bareJID(ev.From)
	if from == s.account.JID {
		return // carbon of a propose one of our own devices sent
	}
	// One the server held while we were offline, from longer ago than a
	// call rings, is long over: it's only logged. A retract or finish that
	// came after it ends any younger one.
	if ev.Delayed && s.now().Sub(ev.SentAt) > ringTimeout {
		slog.Debug("stale call proposal", "sid", ev.SID, "from", from, "sent", ev.SentAt)
		s.logCall(srv, accountIdx, from, true, "missed", 0, ev.SentAt)
		return
	}
	client, err := s.liveClient()
	if err != nil {
		return
	}

	s.callMu.Lock()
	cur := s.call
	s.callMu.Unlock()
	if cur != nil {
		if cur.sid == ev.SID {
			return // the same propose again, as a carbon or from the archive
		}
		if s.replaceCall(ctx, srv, accountIdx, client, cur, ev) {
			return
		}
		if !s.firstWhileBusy(ev.SID) {
			return // told already, as for the current call's
		}
		s.logCall(srv, accountIdx, from, true, "missed", 0, s.now())
		if !s.seesOurPresence(from) {
			// No busy reply either: that too would say we're online.
			broadcast(srv, ui.MissedCallMsg{AccountIdx: accountIdx, From: from, SID: ev.SID})
			return
		}
		// Busy: decline, and tell our other devices (see
		// rejectAndNotifyOwnDevices). The TUI shows it as missed.
		busy := xmpp.JingleReason{Condition: xmpp.ReasonBusy}
		if err := client.RejectCall(ctx, ev.From, ev.SID, busy); err != nil {
			slog.Warn("rejecting call while busy", "sid", ev.SID, "err", err)
		}
		bare := client.JID.Bare().String()
		if err := client.RejectCall(ctx, bare, ev.SID, busy); err != nil {
			slog.Warn("notifying own devices of busy decline", "sid", ev.SID, "err", err)
		}
		ownResource := client.JID.Resourcepart()
		for _, res := range s.ownResources() {
			if res == ownResource || res == "" {
				continue
			}
			if err := client.RejectCall(ctx, bare+"/"+res, ev.SID, busy); err != nil {
				slog.Warn("notifying own device of busy decline", "sid", ev.SID, "resource", res, "err", err)
			}
		}
		broadcast(srv, ui.MissedCallMsg{AccountIdx: accountIdx, From: from, SID: ev.SID})
		return
	}
	c := s.newIncomingCall(srv, accountIdx, client, ev)
	if c == nil {
		return // another call took the slot meanwhile
	}

	// Any answer tells the caller we're online (XEP-0353 §6), so one who
	// can't see our presence gets none until the call is answered.
	if s.seesOurPresence(from) {
		if err := client.RingingCall(ctx, ev.From, ev.SID); err != nil {
			slog.Warn("sending ringing", "sid", ev.SID, "err", err)
		}
	}
	slog.Debug("incoming call proposed", "sid", ev.SID, "from", from, "accountIdx", accountIdx)
	broadcast(srv, ui.IncomingCallMsg{
		AccountIdx: accountIdx, From: from, SID: ev.SID, Media: ev.Media,
	})
	c.startRing(ringtoneFreqsHz, ringtonePattern)
	c.broadcastState(callRingingLocal, "")
	c.watchSetup()
}

// handleJingle drives the XEP-0166 IQ half of the flow.
func (s *accountSession) handleJingle(ctx context.Context, srv *ipc.Server, accountIdx int, ev xmpp.JingleEvent) {
	if t := s.transfer(ev.Jingle.SID); t != nil && t.remoteJID == ev.From {
		t.handleJingle(ctx, ev)
		return
	}
	if _, ok := fileOffer(ev.Jingle); ok && ev.Jingle.Action == xmpp.JingleActionSessionInitiate {
		s.handleFileOffer(ctx, srv, accountIdx, ev)
		return
	}
	c := s.currentCall()
	if c == nil || c.sid != ev.Jingle.SID || !c.jingleFromAllowed(ev.From) {
		// A session-initiate with no propose before it is a caller that
		// skipped XEP-0353.
		if ev.Jingle.Action == xmpp.JingleActionSessionInitiate {
			s.handlePlainInitiate(ctx, srv, accountIdx, ev)
		}
		return
	}
	c.heard()

	switch ev.Jingle.Action {
	case xmpp.JingleActionSessionInitiate:
		// Several may have passed jingleVerdict before the first got here.
		c.mu.Lock()
		again := c.session
		c.session = true
		c.mu.Unlock()
		if again {
			slog.Warn("ignoring a second session-initiate", "sid", c.sid)
			return
		}
		if cond := unsupportedSession(ev.Jingle); cond != "" {
			c.fail(ctx, cond, "peer offered no audio or video call ("+cond+")")
			return
		}
		if err := c.acceptSession(ctx, ev.Jingle); err != nil {
			slog.Warn("accepting jingle session", "sid", c.sid, "err", err)
			c.fail(ctx, xmpp.ReasonFailedApplication, err.Error())
		}

	case xmpp.JingleActionSessionAccept:
		if err := c.applyAnswer(ctx, ev.Jingle); err != nil {
			slog.Warn("applying jingle session-accept", "sid", c.sid, "err", err)
			c.fail(ctx, xmpp.ReasonFailedApplication, err.Error())
		}

	case xmpp.JingleActionTransportInfo:
		c.addRemoteCandidates(ctx, ev.Jingle)

	case xmpp.JingleActionTransportReplace:
		c.applyTransportReplace(ctx, ev.Jingle)

	case xmpp.JingleActionTransportAccept:
		c.applyTransportAccept(ev.Jingle)

	case xmpp.JingleActionTransportReject:
		c.fail(ctx, xmpp.ReasonFailedTransport, "peer rejected connection restart")

	case xmpp.JingleActionContentAdd:
		c.applyContentAdd(ctx, ev.Jingle)

	case xmpp.JingleActionContentAccept:
		c.applyContentAccept(ctx, ev.Jingle)

	case xmpp.JingleActionContentReject:
		c.applyContentReject()

	case xmpp.JingleActionContentRemove:
		c.applyContentRemove(ctx, ev.Jingle)

	case xmpp.JingleActionSessionInfo:
		if ev.Jingle.Mute != nil {
			c.applyPeerMute(ev.Jingle.Mute.Name, true)
			c.applyVideoMute(ev.Jingle.Mute.Name)
		}
		if ev.Jingle.Unmute != nil {
			c.applyPeerMute(ev.Jingle.Unmute.Name, false)
		}
		if ev.Jingle.Ringing != nil {
			c.ringingRemote()
		}
		if ev.Jingle.Hold != nil {
			c.applyHold(true)
		}
		if ev.Jingle.Unhold != nil || ev.Jingle.Active != nil {
			c.applyHold(false)
		}

	case xmpp.JingleActionSessionTerminate:
		c.markTerminated()
		c.end(ctx, "ended", terminateReason(ev.Jingle.Reason))
	}
}

// unsupportedSession is the reason a session-initiate gets terminated with
// before anything else (XEP-0166 §6.3.1): unsupported-applications when
// no content is an RTP session, unsupported-transports when none of those
// is over ICE-UDP. "" when it's a call kage can take.
func unsupportedSession(initiate xmpp.JingleIQ) string {
	cond := xmpp.ReasonUnsupportedApps
	for _, ct := range initiate.Contents {
		if ct.Description == nil {
			continue
		}
		if ct.Transport != nil {
			return ""
		}
		cond = xmpp.ReasonUnsupportedTransports
	}
	return cond
}

// handlePlainInitiate takes a call started with a session-initiate alone,
// no XEP-0353 propose first: it rings as one would, its answer being the
// session-accept, while busy it's terminated as busy. From who we're
// calling ourselves it's answered in place of ours (see yieldToPlain).
// jingleVerdict already refused it if its caller can't see our presence, or
// ours stands over it.
func (s *accountSession) handlePlainInitiate(ctx context.Context, srv *ipc.Server, accountIdx int, ev xmpp.JingleEvent) {
	client, err := s.liveClient()
	if err != nil {
		return
	}
	if cond := unsupportedSession(ev.Jingle); cond != "" {
		slog.Info("terminating jingle session kage can't take", "sid", ev.Jingle.SID, "from", ev.From, "reason", cond)
		if err := client.SendSessionTerminate(ctx, ev.From, ev.Jingle.SID, &xmpp.JingleReason{Condition: cond}); err != nil {
			slog.Warn("terminating unsupported jingle session", "sid", ev.Jingle.SID, "err", err)
		}
		return
	}
	from := bareJID(ev.From)
	initiate := ev.Jingle
	ours := s.yieldToPlain(ctx, client, ev)
	c := &callSession{
		srv: srv, accountIdx: accountIdx, sess: s, client: client,
		peer: from, remoteJID: ev.From, sid: ev.Jingle.SID, incoming: true, plain: true,
		pendingInitiate: &initiate, session: true,
		state: callRingingLocal, contentName: jingleContentName, done: make(chan struct{}),
	}
	s.callMu.Lock()
	busy := s.call != nil
	if !busy {
		s.call = c
	}
	s.callMu.Unlock()
	if busy {
		s.logCall(srv, accountIdx, from, true, "missed", 0, s.now())
		if err := client.SendSessionTerminate(ctx, ev.From, ev.Jingle.SID, &xmpp.JingleReason{Condition: xmpp.ReasonBusy}); err != nil {
			slog.Warn("terminating call while busy", "sid", ev.Jingle.SID, "err", err)
		}
		broadcast(srv, ui.MissedCallMsg{AccountIdx: accountIdx, From: from, SID: ev.Jingle.SID})
		return
	}
	if ours != nil {
		c.answerInPlaceOf(ctx, ours)
		return
	}

	if err := client.SendRinging(ctx, ev.From, c.sid); err != nil {
		slog.Warn("sending ringing", "sid", c.sid, "err", err)
	}
	media := "audio"
	if _, ok := firstContentOfKind(initiate.Contents, "video"); ok {
		media = "video"
	}
	slog.Debug("incoming call without a propose", "sid", c.sid, "from", ev.From)
	broadcast(srv, ui.IncomingCallMsg{AccountIdx: accountIdx, From: from, SID: c.sid, Media: media})
	c.startRing(ringtoneFreqsHz, ringtonePattern)
	c.broadcastState(callRingingLocal, "")
	c.watchSetup()
}

// jingleFromAllowed is whether a Jingle IQ of c's session may come from
// from: only the peer device the session is with, the full JID that
// proposed or proceeded.
func (c *callSession) jingleFromAllowed(from string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.remoteJID != "" && c.remoteJID == from
}

// jingleVerdict decides how an incoming Jingle IQ is answered, before it's
// acted on (see xmpp.Client.SetJingleCheck): one of no session we have
// with its sender gets an unknown-session error, a session-initiate or
// session-accept the session isn't waiting for an out-of-order one. A
// session-initiate of a new session is handleJingle's to settle.
func (s *accountSession) jingleVerdict(from string, jingle xmpp.JingleIQ) xmpp.JingleVerdict {
	if t := s.transfer(jingle.SID); t != nil {
		return t.verdict(from, jingle)
	}
	c := s.currentCall()
	if c == nil || c.sid != jingle.SID {
		if jingle.Action == xmpp.JingleActionSessionInitiate {
			if !s.seesOurPresence(bareJID(from)) || localBlocks.has(s.account.JID, bareJID(from)) {
				return xmpp.JingleServiceUnavailable
			}
			if c != nil && c.standsOver(from, jingle) {
				return xmpp.JingleTieBreak
			}
			return xmpp.JingleOK
		}
		return xmpp.JingleUnknownSession
	}
	if !c.jingleFromAllowed(from) {
		return xmpp.JingleUnknownSession
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	switch jingle.Action {
	case xmpp.JingleActionSessionInitiate:
		if !c.incoming || c.state != callNegotiating || c.session {
			return xmpp.JingleOutOfOrder
		}
	case xmpp.JingleActionSessionAccept:
		waiting := c.state == callNegotiating || c.plain && (c.state == callProposing || c.state == callRingingRemote)
		if c.incoming || !waiting {
			return xmpp.JingleOutOfOrder
		}
	case xmpp.JingleActionContentAdd:
		if len(c.remoteContents)+len(jingle.Contents) > maxCallContents {
			return xmpp.JingleBadRequest
		}
		for _, ct := range jingle.Contents {
			if c.hasContentLocked(ct.Name) {
				return xmpp.JingleBadRequest
			}
		}
	}
	return xmpp.JingleOK
}

// hasContentLocked reports whether the session has a content named name:
// one the peer described, or ours on offer.
func (c *callSession) hasContentLocked(name string) bool {
	if c.pendingShare && c.pendingShareContent.Name == name {
		return true
	}
	return slices.ContainsFunc(c.remoteContents, func(ct xmpp.JingleContent) bool { return ct.Name == name })
}

// handleJingleError acts on the peer refusing a Jingle IQ we sent: the
// session's setup or a transport restart refused, or the peer not knowing
// the session at all, ends the call; a refused content-add is a
// content-reject. Anything else is only logged.
func (s *accountSession) handleJingleError(ctx context.Context, ev xmpp.JingleErrorEvent) {
	if t := s.transfer(ev.SID); t != nil && t.remoteJID == ev.From {
		t.handleJingleError(ev)
		return
	}
	c := s.currentCall()
	if c == nil || c.sid != ev.SID {
		return
	}
	cond := ev.JingleCondition
	if cond == "" {
		cond = ev.Condition
	}
	switch {
	case ev.Action == xmpp.JingleActionSessionTerminate:
	case ev.JingleCondition == "unknown-session", ev.Condition == "item-not-found",
		ev.Action == xmpp.JingleActionSessionInitiate:
		// No session at the peer's end to terminate.
		c.markTerminated()
		c.end(ctx, "failed", "peer refused "+ev.Action+" ("+cond+")")
	case ev.Action == xmpp.JingleActionSessionAccept:
		c.fail(ctx, xmpp.ReasonFailedApplication, "peer refused "+ev.Action+" ("+cond+")")
	case ev.Action == xmpp.JingleActionTransportReplace,
		ev.Action == xmpp.JingleActionTransportAccept:
		c.fail(ctx, xmpp.ReasonFailedTransport, "peer refused "+ev.Action+" ("+cond+")")
	case ev.Action == xmpp.JingleActionContentAdd:
		c.applyContentReject()
	default:
		slog.Info("peer refused a jingle iq", "sid", c.sid, "action", ev.Action, "condition", cond)
	}
}

// reasonText is what a XEP-0166 reason the peer gave reads as. "declined"
// is what callOutcome tells a declined call by.
var reasonText = map[string]string{
	xmpp.ReasonAlternativeSession:     "moved to another session",
	xmpp.ReasonBusy:                   "busy",
	xmpp.ReasonCancel:                 "cancelled",
	xmpp.ReasonConnectivityError:      "connection failed",
	xmpp.ReasonDecline:                "declined",
	xmpp.ReasonExpired:                "expired",
	xmpp.ReasonFailedApplication:      "peer's call app failed",
	xmpp.ReasonFailedTransport:        "connection failed",
	xmpp.ReasonGeneralError:           "peer error",
	xmpp.ReasonGone:                   "peer gone",
	xmpp.ReasonIncompatibleParameters: "incompatible call settings",
	xmpp.ReasonMediaError:             "media error",
	xmpp.ReasonSecurityError:          "security error",
	xmpp.ReasonSuccess:                "terminated",
	xmpp.ReasonTimeout:                "timed out",
	xmpp.ReasonUnsupportedApps:        "peer can't do this kind of call",
	xmpp.ReasonUnsupportedTransports:  "peer can't connect this way",
}

// terminateReason is why the peer says the call ended, for the TUI.
func terminateReason(r *xmpp.JingleReason) string {
	if r == nil {
		return "terminated"
	}
	if text, ok := reasonText[r.Condition]; ok {
		return text
	}
	if r.Text != "" {
		return r.Text
	}
	return "terminated"
}

// --- media/SDP negotiation ----------------------------------------------

// errCallEnded is a call hung up while it was being set up.
var errCallEnded = errors.New("the call has ended")

// setupPeer creates the peer connection with every callback registered
// before any description is applied: OnTrack set later misses the remote
// audio track.
func (c *callSession) setupPeer(ctx context.Context) (*call.PeerConnection, error) {
	pc, err := c.newPeerConnection(ctx)
	if err != nil {
		return nil, err
	}
	if err := c.takePeer(pc); err != nil {
		return nil, err
	}

	pc.OnTrack(func(track *webrtc.TrackRemote) {
		if track.Kind() == webrtc.RTPCodecTypeVideo {
			go recoverAndLog(c.sid, "playRemoteVideo", func() { c.playRemoteVideo(pc, track) })
			return
		}
		go recoverAndLog(c.sid, "playRemote", func() { c.playRemote(track) })
	})
	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		// Run off pion's own goroutine: both branches take c.mu and one of
		// them tears the connection down.
		go recoverAndLog(c.sid, "onConnectionState", func() { c.onConnectionState(ctx, state) })
	})
	pc.OnICECandidate(func(cand *webrtc.ICECandidate) {
		if cand == nil {
			return // gathering complete
		}
		c.sendCandidate(ctx, jingleCandidateFromICE(cand))
	})
	return pc, nil
}

// takePeer makes pc the call's, for end to close; or closes it, if the call
// ended while ICE servers were asked for and end has nothing left to do.
func (c *callSession) takePeer(pc *call.PeerConnection) error {
	c.mu.Lock()
	ended := c.state == callEnded
	if !ended {
		c.pc = pc
	}
	c.mu.Unlock()
	if ended {
		pc.Close()
		return errCallEnded
	}
	return nil
}

// initiateSession is the outgoing path once the callee has proceeded: build
// the offer and send it as a session-initiate.
func (c *callSession) initiateSession(ctx context.Context) error {
	pc, err := c.setupPeer(ctx)
	if err != nil {
		return err
	}

	c.mu.Lock()
	autoVideo, autoCamera := c.autoStartVideo, c.autoStartVideoUseCamera
	c.mu.Unlock()
	// A video call offers its video in the first offer, not as a later
	// content-add: Conversations answers a content-add with an ICE restart
	// that never completes, losing the video.
	if autoVideo {
		if err := pc.AddVideoTrack(); err != nil {
			return fmt.Errorf("adding video track: %w", err)
		}
		c.mu.Lock()
		c.videoUseCamera, c.videoOffered = autoCamera, true
		// Consumed, or onConnectionState would add a second video m-line.
		c.autoStartVideo = false
		c.mu.Unlock()
	}

	offer, err := pc.CreateOffer()
	if err != nil {
		return err
	}
	contents, err := jingleContentsFromSDP(offer, !c.incoming)
	if err != nil {
		return err
	}
	// Stashed for applyAnswer, once the callee's session-accept carries
	// their half of the fingerprint comparison (see checkFingerprints).
	c.mu.Lock()
	c.localFingerprint = firstFingerprint(contents)
	c.mu.Unlock()

	group := bundleGroup(contentNames(contents))
	c.withGathered(pc, contents)
	c.mu.Lock()
	ended, remote := c.state == callEnded, c.remoteJID
	c.initiated = !ended
	c.mu.Unlock()
	if ended {
		return errCallEnded
	}
	if err := c.conn().SendSessionInitiate(ctx, remote, xmpp.JingleIQ{SID: c.sid, Group: group, Contents: contents}); err != nil {
		return err
	}
	c.mu.Lock()
	c.session = true
	ended = c.state == callEnded
	c.mu.Unlock()
	if ended {
		// While it was being sent: end had no session to terminate yet.
		c.terminate(ctx, xmpp.ReasonCancel)
		return errCallEnded
	}
	// Only once session-initiate is sent, see rememberTransport.
	c.rememberTransport(contents)
	c.flushLocalCandidates(ctx)
	return nil
}

// acceptSession is the incoming path: apply the caller's offer, answer it,
// and send that answer back as a session-accept.
func (c *callSession) acceptSession(ctx context.Context, jingle xmpp.JingleIQ) error {
	pc, err := c.setupPeer(ctx)
	if err != nil {
		return err
	}
	offer, err := sdpFromJingle(jingle.Contents, jingle.Group, webrtc.SDPTypeOffer, c.incoming)
	if err != nil {
		return err
	}
	if err := pc.SetRemoteDescription(offer); err != nil {
		return err
	}
	c.markRemoteSet()

	// A video call offering video both ways, as Conversations and Dino do,
	// gets our video on that same content: they reject a content-add of
	// our own once the call has video. Capture starts once we share.
	if in, ok := firstContentOfKind(jingle.Contents, "video"); ok && canRespondSend(in.Senders) {
		if err := pc.AttachVideoTrack(); err != nil {
			slog.Debug("answering without our video", "sid", c.sid, "err", err)
		} else {
			c.mu.Lock()
			c.videoNegotiated = true
			c.mu.Unlock()
		}
	}

	answer, err := pc.CreateAnswer()
	if err != nil {
		return err
	}
	contents, err := jingleContentsFromSDP(answer, !c.incoming)
	if err != nil {
		return err
	}
	// Echo the initiator's content names so both ends agree on the mid,
	// matched by media kind, not position: the offer may list video first.
	for i := range contents {
		if contents[i].Description == nil {
			continue
		}
		if in, ok := firstContentOfKind(jingle.Contents, contents[i].Description.Media); ok && in.Name != "" {
			contents[i].Name = in.Name
		}
	}
	contents = answerOffered(contents, jingle.Contents)
	c.checkFingerprints(firstFingerprint(contents), connectedFingerprint(offer))
	c.broadcastState(c.currentState(), "")

	c.mu.Lock()
	c.remoteContents = jingle.Contents
	c.remoteGroup = jingle.Group
	c.mu.Unlock()

	c.mu.Lock()
	ended, remote := c.state == callEnded, c.remoteJID
	c.mu.Unlock()
	if ended {
		return errCallEnded
	}

	// A group is only answered to one offered (RFC 9143).
	var group *xmpp.JingleGroup
	if jingle.Group != nil {
		group = bundleGroup(contentNames(contents))
	}
	c.withGathered(pc, contents)
	if err := c.conn().SendSessionAccept(ctx, remote, xmpp.JingleIQ{SID: c.sid, Group: group, Contents: contents}); err != nil {
		return err
	}
	// Only once session-accept is sent, see rememberTransport.
	c.rememberTransport(contents)
	c.flushLocalCandidates(ctx)
	return nil
}

// canRespondSend reports whether an offered content's senders let us, the
// responder, send on it. No senders attribute means both (XEP-0166).
func canRespondSend(senders string) bool {
	return senders == "" || senders == "both" || senders == "responder"
}

// applyAnswer is the outgoing path's final signaling step: the callee's
// session-accept becomes our remote description.
func (c *callSession) applyAnswer(ctx context.Context, jingle xmpp.JingleIQ) error {
	answer, err := sdpFromJingle(jingle.Contents, jingle.Group, webrtc.SDPTypeAnswer, c.incoming)
	if err != nil {
		return err
	}
	_, video := firstContentOfKind(jingle.Contents, "video")
	c.mu.Lock()
	pc, videoOffered := c.pc, c.videoOffered
	c.mu.Unlock()
	if pc == nil {
		return fmt.Errorf("session-accept before any offer was sent")
	}
	if video && !videoOffered {
		// Taken, it would start our screen capture unasked.
		return fmt.Errorf("session-accept has video, which wasn't offered")
	}
	if err := pc.SetRemoteDescription(answer); err != nil {
		return err
	}
	c.markRemoteSet()

	c.mu.Lock()
	c.remoteContents = jingle.Contents
	c.remoteGroup = jingle.Group
	localFP := c.localFingerprint
	// A call with no XEP-0353 rang until this answer.
	answered := c.plain && (c.state == callProposing || c.state == callRingingRemote)
	if answered {
		c.state = callNegotiating
	}
	c.mu.Unlock()
	if answered {
		c.stopRing()
	}
	c.checkFingerprints(localFP, connectedFingerprint(answer))
	c.broadcastState(c.currentState(), "")

	// A video call's video was in the offer (see initiateSession): once the
	// answer accepts it, capture starts, as applyContentAccept does.
	if video {
		c.mu.Lock()
		c.videoNegotiated = true
		c.mu.Unlock()
		c.beginScreenShareCapture(pc)
	}
	return nil
}

// checkFingerprints computes the SAS and checks remoteFP against the
// contact's pinned one (see checkAndPinCallFingerprint). No-op without both
// fingerprints, rather than a false "changed" alarm.
func (c *callSession) checkFingerprints(localFP, remoteFP string) {
	if localFP == "" || remoteFP == "" {
		return
	}
	sas := computeSAS(localFP, remoteFP)
	changed := checkAndPinCallFingerprint(context.Background(), c.sess.db, c.sess.account.JID, c.peer, remoteFP)
	c.mu.Lock()
	c.localFingerprint, c.remoteFingerprint = localFP, remoteFP
	c.fingerprintSAS, c.fingerprintChanged = sas, changed
	c.mu.Unlock()
	if changed {
		slog.Warn("call peer's DTLS fingerprint differs from the previously pinned one", "sid", c.sid, "peer", c.peer)
	}
}

const (
	// maxRemoteCandidates is how many of the peer's candidates are taken
	// for one set of its ICE credentials: each is something to probe.
	maxRemoteCandidates = 128
	// maxRingingDevices is how many of the callee's devices are remembered
	// as ringing.
	maxRingingDevices = 64
	// maxCallContents is how many contents a call may have, each media kept
	// open for the rest of it.
	maxCallContents = 16
)

// gatherWait bounds how long a session-initiate or session-accept waits for
// candidates to carry.
var gatherWait = 500 * time.Millisecond

// withGathered puts the candidates gathered so far, waiting up to
// gatherWait for gathering to finish, in contents' bundle-tag transport
// (XEP-0176 §5.2, §5.4): fewer round trips than trickling each. The rest
// trickle once the stanza is sent.
func (c *callSession) withGathered(pc *call.PeerConnection, contents []xmpp.JingleContent) {
	if len(contents) == 0 || contents[0].Transport == nil {
		return
	}
	select {
	case <-pc.GatheringDone():
	case <-time.After(gatherWait):
	case <-c.done:
	}
	c.mu.Lock()
	gathered := c.pendingLocal
	c.pendingLocal = nil
	c.mu.Unlock()
	t := *contents[0].Transport
	t.Candidates = append(append([]xmpp.ICECandidate(nil), t.Candidates...), gathered...)
	contents[0].Transport = &t
}

// rememberTransport records our ICE credentials and content name for trickled
// transport-info IQs, and sets signalingReady, letting sendCandidate (on
// pion's goroutine) send. Call it only after the stanza establishing these
// credentials is sent: peers silently drop a candidate for a session they
// don't know yet, which can leave ICE stuck.
func (c *callSession) rememberTransport(contents []xmpp.JingleContent) {
	// Bundled, so every content shares the credentials, but candidates must
	// be labelled with the bundle-tag content: the first m= section (RFC
	// 8843), which is contents[0]. Conversations attributes a candidate only
	// to the content it names.
	if len(contents) == 0 || contents[0].Transport == nil {
		return
	}
	content := contents[0]
	c.mu.Lock()
	c.contentName = content.Name
	c.ufrag = content.Transport.Ufrag
	c.pwd = content.Transport.Pwd
	c.signalingReady = true
	c.mu.Unlock()
}

// sendCandidate trickles one locally-gathered candidate to the peer, or
// queues it if our own session-initiate/-accept isn't on the wire yet.
func (c *callSession) sendCandidate(ctx context.Context, cand xmpp.ICECandidate) {
	c.mu.Lock()
	if !c.signalingReady {
		c.pendingLocal = append(c.pendingLocal, cand)
		c.mu.Unlock()
		return
	}
	remote, name, ufrag, pwd := c.remoteJID, c.contentName, c.ufrag, c.pwd
	c.mu.Unlock()

	if remote == "" {
		return
	}
	content := jingleTransportInfoContent(name, ufrag, pwd, cand)
	content.Creator = c.creator(name)
	if err := c.conn().SendTransportInfo(ctx, remote, c.sid, content); err != nil {
		slog.Warn("trickling ice candidate", "sid", c.sid, "err", err)
	}
}

// holdLocalCandidates has the candidates gathered from here on, for new ICE
// credentials, wait until those are sent (see rememberTransport); what still
// waited was for the old ones.
func (c *callSession) holdLocalCandidates() {
	c.mu.Lock()
	c.signalingReady, c.pendingLocal = false, nil
	c.mu.Unlock()
}

func (c *callSession) flushLocalCandidates(ctx context.Context) {
	c.mu.Lock()
	pending := c.pendingLocal
	c.pendingLocal = nil
	c.mu.Unlock()
	for _, cand := range pending {
		c.sendCandidate(ctx, cand)
	}
}

// addRemoteCandidates applies (or queues, if the peer's description hasn't
// been set yet) the candidates in a transport-info, or restarts ICE when it
// brings new credentials.
func (c *callSession) addRemoteCandidates(ctx context.Context, jingle xmpp.JingleIQ) {
	if c.remoteRestart(jingle) {
		if err := c.acceptRemoteRestart(ctx, jingle); err != nil {
			slog.Warn("taking the peer's ice restart", "sid", c.sid, "err", err)
		}
		return
	}
	for _, content := range jingle.Contents {
		if content.Transport == nil {
			continue
		}
		for _, cand := range content.Transport.Candidates {
			c.mu.Lock()
			if c.remoteCandidates >= maxRemoteCandidates {
				c.mu.Unlock()
				slog.Debug("ignoring the peer's further ice candidates", "sid", c.sid)
				return
			}
			c.remoteCandidates++
			if !c.remoteSet || c.pc == nil {
				c.pendingRemote = append(c.pendingRemote, cand)
				c.mu.Unlock()
				continue
			}
			pc, mid := c.pc, c.contentName
			c.mu.Unlock()
			if err := pc.AddICECandidate(iceCandidateInit(cand, mid)); err != nil {
				slog.Warn("adding remote ice candidate", "sid", c.sid, "err", err)
			}
		}
	}
}

// remoteRestart reports whether a transport-info restarts ICE: it carries
// ICE credentials other than the peer's current ones (XEP-0176 §5.9).
func (c *callSession) remoteRestart(jingle xmpp.JingleIQ) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.remoteSet || c.pc == nil || len(c.remoteContents) == 0 || c.remoteContents[0].Transport == nil {
		return false
	}
	current := c.remoteContents[0].Transport.Ufrag
	for _, ct := range jingle.Contents {
		if ct.Transport != nil && ct.Transport.Ufrag != "" {
			return ct.Transport.Ufrag != current
		}
	}
	return false
}

// acceptRemoteRestart takes the peer's ICE restart by transport-info: its
// new credentials and candidates are applied as an offer, and our own new
// credentials go back in a transport-info, our candidates trickled after.
func (c *callSession) acceptRemoteRestart(ctx context.Context, jingle xmpp.JingleIQ) error {
	c.mu.Lock()
	pc, remote, restarting := c.pc, c.remoteJID, c.restarting
	merged, group := withTransport(c.remoteContents, jingle.Contents), c.remoteGroup
	c.mu.Unlock()
	if restarting {
		// Both sides restarting at once: ours goes on, the peer's
		// transport-accept to it settles both.
		return fmt.Errorf("restarting ourselves already")
	}
	slog.Debug("peer restarted ice", "sid", c.sid)
	offer, err := sdpFromJingle(merged, group, webrtc.SDPTypeOffer, c.incoming)
	if err != nil {
		return fmt.Errorf("parsing: %w", err)
	}
	if err := pc.SetRemoteDescription(offer); err != nil {
		return fmt.Errorf("applying: %w", err)
	}
	c.mu.Lock()
	c.remoteContents, c.remoteCandidates = merged, 0
	c.mu.Unlock()
	c.holdLocalCandidates()
	answer, err := pc.CreateAnswer()
	if err != nil {
		return fmt.Errorf("answering: %w", err)
	}
	contents, err := jingleContentsFromSDP(answer, !c.incoming)
	if err != nil || len(contents) == 0 || contents[0].Transport == nil {
		return fmt.Errorf("building our new credentials: %v", err)
	}
	first := contents[0]
	ours := xmpp.JingleContent{Creator: c.creator(first.Name), Name: first.Name, Transport: &xmpp.ICEUDPTransport{Ufrag: first.Transport.Ufrag, Pwd: first.Transport.Pwd}}
	if err := c.conn().SendTransportInfo(ctx, remote, c.sid, ours); err != nil {
		return fmt.Errorf("sending our new credentials: %w", err)
	}
	c.rememberTransport(contents)
	c.flushLocalCandidates(ctx)
	return nil
}

// markRemoteSet unblocks any candidates that arrived ahead of the peer's
// description.
func (c *callSession) markRemoteSet() {
	c.mu.Lock()
	c.remoteSet = true
	pending := c.pendingRemote
	c.pendingRemote = nil
	pc, mid := c.pc, c.contentName
	c.mu.Unlock()
	if pc == nil {
		return
	}

	for _, cand := range pending {
		if err := pc.AddICECandidate(iceCandidateInit(cand, mid)); err != nil {
			slog.Warn("adding queued remote ice candidate", "sid", c.sid, "err", err)
		}
	}
}

func (c *callSession) onConnectionState(ctx context.Context, state webrtc.PeerConnectionState) {
	slog.Debug("peer connection state changed", "sid", c.sid, "state", state.String())
	switch state {
	case webrtc.PeerConnectionStateConnected:
		c.mu.Lock()
		if c.state == callEnded {
			c.mu.Unlock()
			return
		}
		already := c.mediaStarted
		c.mediaStarted = true
		if !already {
			c.connectedAt = time.Now()
		}
		c.state = callConnected
		c.restarting = false
		c.restartAttempts = 0
		if c.disconnectTimer != nil {
			c.disconnectTimer.Stop()
			c.disconnectTimer = nil
		}
		if c.recoveryTimer != nil {
			c.recoveryTimer.Stop()
			c.recoveryTimer = nil
		}
		c.mu.Unlock()
		if already {
			return // an ICE recovery after a blip, not a new call
		}
		if err := c.startMedia(); err != nil {
			slog.Warn("starting call audio", "sid", c.sid, "err", err)
			c.fail(ctx, xmpp.ReasonMediaError, err.Error())
			return
		}
		c.startQualitySampler()
		c.broadcastState(callConnected, "")

		c.mu.Lock()
		autoVideo, autoCamera := c.autoStartVideo, c.autoStartVideoUseCamera
		c.autoStartVideo = false
		c.mu.Unlock()
		if autoVideo {
			if err := c.startVideoShare(autoCamera); err != nil {
				slog.Warn("auto-starting video", "sid", c.sid, "camera", autoCamera, "err", err)
				c.broadcastNotice(fmt.Sprintf("couldn't start %s: %v", videoSourceLabel(autoCamera), err))
			}
		}
	case webrtc.PeerConnectionStateFailed:
		c.armRecoveryDeadline()
		c.handleICEFailure(ctx)
	case webrtc.PeerConnectionStateDisconnected:
		c.armRecoveryDeadline()
		c.scheduleDisconnectCheck(ctx)
	case webrtc.PeerConnectionStateClosed:
		// Also how a normal hangup by the peer looks: their connection closes
		// before their session-terminate arrives. So not "connection lost".
		c.end(ctx, "ended", "call ended")
	}
}

// handleICEFailure reacts to a failed connection, or one still disconnected
// past its grace period: ending the call if it never connected or restarts
// ran out, else restarting ICE if we're the initiator. The responder waits
// for the initiator's transport-replace.
func (c *callSession) handleICEFailure(ctx context.Context) {
	c.mu.Lock()
	if c.state != callConnected {
		reason := "ice connection failed"
		if c.relayed {
			reason = "couldn't connect through the relay"
		}
		c.mu.Unlock()
		c.fail(ctx, xmpp.ReasonFailedTransport, reason)
		return
	}
	if c.incoming || c.restarting {
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	c.attemptICERestart(ctx)
}

// recoveryTimeout bounds how long a connected call's lost connection may
// take to come back. Neither side's ICE restart ends on its own when the
// peer is gone for good: the initiator waits on a transport-accept, the
// responder on a transport-replace, that never arrive.
var recoveryTimeout = 30 * time.Second

// armRecoveryDeadline starts recoveryTimeout for a connected call losing its
// connection, unless already running. Connecting again stops it.
func (c *callSession) armRecoveryDeadline() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state != callConnected || c.recoveryTimer != nil {
		return
	}
	if c.sess != nil {
		// Restarting takes our server: a connection to it lost with the
		// same network is noticed now, not at the next keepalive.
		go recoverAndLog(c.sid, "checking the connection", c.sess.checkAlive)
	}
	c.recoveryTimer = time.AfterFunc(recoveryTimeout, func() {
		c.mu.Lock()
		c.recoveryTimer = nil
		state := c.state
		c.mu.Unlock()
		if state != callConnected {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		c.terminate(ctx, xmpp.ReasonConnectivityError)
		c.end(ctx, "ended", "connection lost")
	})
}

// scheduleDisconnectCheck re-checks the connection after iceDisconnectGrace.
func (c *callSession) scheduleDisconnectCheck(ctx context.Context) {
	c.mu.Lock()
	if c.disconnectTimer != nil {
		c.mu.Unlock()
		return
	}
	c.disconnectTimer = time.AfterFunc(iceDisconnectGrace, func() {
		c.mu.Lock()
		c.disconnectTimer = nil
		pc, state := c.pc, c.state
		c.mu.Unlock()
		if state != callConnected || pc == nil {
			return
		}
		switch pc.ConnectionState() {
		case webrtc.PeerConnectionStateDisconnected, webrtc.PeerConnectionStateFailed:
			c.handleICEFailure(ctx)
		}
	})
	c.mu.Unlock()
}

// attemptICERestart sends a transport-replace with fresh ICE credentials
// (XEP-0176 §5.9), which the peer's transport-accept completes. If it can't
// be sent, scheduleRestartRetry tries again.
func (c *callSession) attemptICERestart(ctx context.Context) {
	c.mu.Lock()
	if c.restarting {
		c.mu.Unlock()
		return
	}
	if conn := c.conn(); conn != nil && conn.Ended() {
		// The network that dropped the call dropped our server too. Not
		// counted as an attempt: recoveryTimeout bounds the wait.
		attempt := c.restartAttempts + 1
		c.mu.Unlock()
		c.scheduleRestartRetry(ctx, attempt)
		return
	}
	c.restartAttempts++
	attempt := c.restartAttempts
	if attempt > maxICERestarts {
		c.mu.Unlock()
		c.terminate(ctx, xmpp.ReasonConnectivityError)
		c.end(ctx, "ended", fmt.Sprintf("connection lost after %d restart attempts", maxICERestarts))
		return
	}
	c.restarting = true
	pc, remote := c.pc, c.remoteJID
	c.mu.Unlock()

	if pc == nil || remote == "" {
		c.mu.Lock()
		c.restarting = false
		c.mu.Unlock()
		return
	}

	c.holdLocalCandidates()
	offer, err := pc.RestartICE()
	if err != nil {
		slog.Warn("restarting ice", "sid", c.sid, "attempt", attempt, "err", err)
		c.scheduleRestartRetry(ctx, attempt)
		return
	}
	contents, err := jingleContentsFromSDP(offer, !c.incoming)
	if err != nil || len(contents) == 0 {
		slog.Warn("building transport-replace from restart offer", "sid", c.sid, "attempt", attempt, "err", err)
		c.scheduleRestartRetry(ctx, attempt)
		return
	}
	// The bundle-tag content (first m-line, whichever kind it is) - see
	// rememberTransport's doc for why this can't be hardcoded to "audio".
	content := contents[0]
	replaceContent := xmpp.JingleContent{Creator: c.creator(content.Name), Name: content.Name, Transport: content.Transport}
	if err := c.conn().SendTransportReplace(ctx, remote, c.sid, replaceContent); err != nil {
		slog.Warn("sending transport-replace", "sid", c.sid, "attempt", attempt, "err", err)
		c.scheduleRestartRetry(ctx, attempt)
		return
	}
	// Only once transport-replace is sent, see rememberTransport.
	c.rememberTransport(contents)
	c.flushLocalCandidates(ctx)
}

// scheduleRestartRetry backs off, then restarts ICE again unless the call
// recovered or ended.
func (c *callSession) scheduleRestartRetry(ctx context.Context, attempt int) {
	c.mu.Lock()
	c.restarting = false
	c.mu.Unlock()

	backoff := time.Second << uint(attempt-1)
	if backoff > 8*time.Second {
		backoff = 8 * time.Second
	}
	time.AfterFunc(backoff, func() {
		select {
		case <-c.done:
			return
		default:
		}
		c.mu.Lock()
		state := c.state
		c.mu.Unlock()
		if state != callConnected {
			return
		}
		c.attemptICERestart(ctx)
	})
}

// applyTransportReplace is the responder side of an ICE restart: pion
// restarts ICE on the offer's new credentials, and we answer with
// transport-accept, or transport-reject for a malformed replace.
func (c *callSession) applyTransportReplace(ctx context.Context, jingle xmpp.JingleIQ) {
	if err := c.acceptTransportReplace(ctx, jingle); err != nil {
		slog.Warn("rejecting transport-replace", "sid", c.sid, "err", err)
		c.mu.Lock()
		remote := c.remoteJID
		c.mu.Unlock()
		if err := c.conn().SendTransportReject(ctx, remote, c.sid); err != nil {
			slog.Warn("sending transport-reject", "sid", c.sid, "err", err)
		}
	}
}

// acceptTransportReplace restarts ICE as the peer's transport-replace
// asks, answering it with a transport-accept.
func (c *callSession) acceptTransportReplace(ctx context.Context, jingle xmpp.JingleIQ) error {
	c.mu.Lock()
	pc, remote, state := c.pc, c.remoteJID, c.state
	merged, group := withTransport(c.remoteContents, jingle.Contents), c.remoteGroup
	c.mu.Unlock()
	if pc == nil || state != callConnected {
		return fmt.Errorf("no connected call to restart (state %s)", state)
	}

	offer, err := sdpFromJingle(merged, group, webrtc.SDPTypeOffer, c.incoming)
	if err != nil {
		return fmt.Errorf("parsing: %w", err)
	}
	if err := pc.SetRemoteDescription(offer); err != nil {
		return fmt.Errorf("applying: %w", err)
	}
	c.mu.Lock()
	c.remoteContents, c.remoteCandidates = merged, 0
	c.mu.Unlock()
	c.markRemoteSet()

	c.holdLocalCandidates()
	answer, err := pc.CreateAnswer()
	if err != nil {
		return fmt.Errorf("answering: %w", err)
	}
	contents, err := jingleContentsFromSDP(answer, !c.incoming)
	if err != nil || len(contents) == 0 {
		return fmt.Errorf("building transport-accept: %v", err)
	}
	// The bundle-tag content (first m-line, whichever kind it is) - see
	// rememberTransport's doc for why this can't be hardcoded to "audio".
	content := contents[0]
	acceptContent := xmpp.JingleContent{Creator: c.creator(content.Name), Name: content.Name, Transport: content.Transport}
	if err := c.conn().SendTransportAccept(ctx, remote, c.sid, acceptContent); err != nil {
		slog.Warn("sending transport-accept", "sid", c.sid, "err", err)
	}
	// Only once transport-accept is sent, see rememberTransport.
	c.rememberTransport(contents)
	c.flushLocalCandidates(ctx)
	return nil
}

// applyTransportAccept completes our ICE restart with the peer's answer.
func (c *callSession) applyTransportAccept(jingle xmpp.JingleIQ) {
	c.mu.Lock()
	pc := c.pc
	merged, group := withTransport(c.remoteContents, jingle.Contents), c.remoteGroup
	c.mu.Unlock()
	if pc == nil {
		return
	}
	answer, err := sdpFromJingle(merged, group, webrtc.SDPTypeAnswer, c.incoming)
	if err != nil {
		slog.Warn("parsing transport-accept", "sid", c.sid, "err", err)
		return
	}
	if err := pc.SetRemoteDescription(answer); err != nil {
		slog.Warn("applying transport-accept", "sid", c.sid, "err", err)
		return
	}
	c.mu.Lock()
	c.remoteContents, c.remoteCandidates = merged, 0
	c.restarting = false
	c.mu.Unlock()
}

// startMedia opens the audio devices and sends the mic. Receiving starts in
// OnTrack. Without a mic, the call goes on without it.
func (c *callSession) startMedia() error {
	enc, err := call.NewEncoder()
	if err != nil {
		return err
	}
	playout, err := call.NewPlayout()
	if err != nil {
		return err
	}
	input, output := currentAudioDevices()
	spk, err := call.NewSpeakerFrom(output, playout.NextFrame)
	if err != nil {
		return err
	}

	c.mu.Lock()
	if c.state == callEnded {
		c.mu.Unlock()
		spk.Close()
		return errCallEnded
	}
	c.enc, c.playout, c.spk = enc, playout, spk
	c.mu.Unlock()

	if spk.UsingDefaultInstead() {
		slog.Info("picked speaker not connected, using the default", "sid", c.sid, "device", output)
		c.broadcastNotice(fmt.Sprintf("speaker %q isn't connected - using the default", output))
	}
	if err := c.switchMic(input); err != nil {
		slog.Warn("opening capture device, proceeding without mic", "sid", c.sid, "err", err)
		c.broadcastNotice(fmt.Sprintf("no microphone - they can't hear you: %v", err))
	}
	return nil
}

// switchMic makes the named device the call's mic. The old pump is awaited
// before the new one starts: both use the one Opus encoder.
func (c *callSession) switchMic(device string) error {
	mic, err := call.NewMic(device)
	if err != nil {
		return err
	}
	if mic.UsingDefaultInstead() {
		slog.Info("picked microphone not connected, using the default", "sid", c.sid, "device", device)
		c.broadcastNotice(fmt.Sprintf("microphone %q isn't connected - using the default", device))
	}
	stop, done := make(chan struct{}), make(chan struct{})
	c.mu.Lock()
	if c.state == callEnded {
		c.mu.Unlock()
		mic.Close()
		return nil
	}
	old, oldStop, oldDone := c.mic, c.micStop, c.micDone
	c.mic, c.micStop, c.micDone = mic, stop, done
	pc, enc := c.pc, c.enc
	c.mu.Unlock()

	if oldStop != nil {
		close(oldStop)
		<-oldDone
	}
	if old != nil {
		old.Close()
	}
	go recoverAndLog(c.sid, "micPump", func() {
		defer close(done)
		c.pumpMic(mic, stop, enc, pc)
	})
	return nil
}

// pumpMic encodes and sends mic's frames until stop or the call ends,
// mixing in desktop audio while there is any (see syncDesktopAudio) - the
// mic's clock paces both, so a call whose mic failed to open sends no
// desktop audio either. Muting silences only the mic: shared desktop audio
// keeps going. With desktop audio mixed in, the encoder is retuned for
// music.
func (c *callSession) pumpMic(mic *call.Mic, stop <-chan struct{}, enc *call.Encoder, pc *call.PeerConnection) {
	const frameDuration = call.FrameMillis * time.Millisecond
	music := false
	lossPct := int32(0)
	for {
		select {
		case <-c.done:
			return
		case <-stop:
			return
		case frame := <-mic.Frames():
			c.mu.Lock()
			muted, desktop, held := c.muted, c.desktop, c.held
			c.mu.Unlock()
			if held {
				continue
			}
			var extra []int16
			if desktop != nil {
				var ended bool
				extra, ended = nextDesktopFrame(desktop.Frames())
				if extra != nil {
					call.ScaleFrame(extra, int(desktopAudioVolume.Load()))
				}
				if ended {
					go c.desktopAudioEnded(desktop)
				}
			}
			switch {
			case muted && extra == nil:
				continue // drop the frame rather than encode+send while muted
			case muted:
				frame = extra
			case extra != nil:
				call.MixFrame(frame, extra)
			}
			if (desktop != nil) != music {
				music = desktop != nil
				if err := enc.SetMusic(music); err != nil {
					slog.Warn("retuning call audio encoder", "sid", c.sid, "music", music, "err", err)
				}
			}
			if loss := c.linkLossPct.Load(); loss != lossPct {
				lossPct = loss
				if err := enc.SetLossRate(int(loss)); err != nil {
					slog.Warn("telling call audio encoder of loss", "sid", c.sid, "loss_pct", loss, "err", err)
				}
			}
			packet, err := enc.Encode(frame)
			if err != nil {
				slog.Warn("encoding call audio", "sid", c.sid, "err", err)
				continue
			}
			if err := pc.WriteSample(packet, frameDuration); err != nil {
				slog.Warn("writing call audio", "sid", c.sid, "err", err)
				return
			}
		}
	}
}

// nextDesktopFrame takes the next captured desktop audio frame without
// waiting for one, skipping ahead when frames have piled up (the two
// clocks drift) so the desktop audio stays close to real time. ended
// reports the capture has stopped (frames closed).
func nextDesktopFrame(frames <-chan []int16) (frame []int16, ended bool) {
	const maxBacklog = 3
	for {
		select {
		case next, ok := <-frames:
			if !ok {
				return frame, true
			}
			frame = next
			if len(frames) <= maxBacklog {
				return frame, false
			}
		default:
			return frame, false
		}
	}
}

// desktopAudioEnded drops a desktop audio capture that stopped on its own
// (PipeWire restarted, pw-record crashed) and tells the user, who'd
// otherwise keep sharing believing the audio goes along.
func (c *callSession) desktopAudioEnded(d *call.DesktopAudio) {
	c.mu.Lock()
	ours := c.desktop == d
	if ours {
		c.desktop = nil
	}
	c.mu.Unlock()
	if !ours {
		return
	}
	d.Close()
	c.broadcastNotice(fmt.Sprintf("desktop audio stopped: %v", d.Err()))
}

// syncDesktopAudio starts or stops capturing desktop audio to match whether
// it should be flowing right now: while we're sharing the screen (not the
// camera) and desktop audio is enabled. Called on every change to either.
func (c *callSession) syncDesktopAudio() {
	want := func() bool {
		return c.state == callConnected && c.sharing && !c.videoUseCamera && desktopAudioEnabled.Load()
	}
	c.mu.Lock()
	wanted, running := want(), c.desktop
	if !wanted && running != nil {
		c.desktop = nil
	}
	c.mu.Unlock()
	if wanted == (running != nil) {
		return
	}
	if !wanted {
		running.Close()
		c.broadcastUpdate()
		return
	}

	d, err := call.NewDesktopAudio()
	if err != nil {
		slog.Warn("starting desktop audio", "sid", c.sid, "err", err)
		c.broadcastNotice(fmt.Sprintf("no desktop audio: %v", err))
		return
	}
	c.mu.Lock()
	if c.desktop != nil || !want() {
		c.mu.Unlock()
		d.Close()
		return
	}
	c.desktop = d
	c.mu.Unlock()
	c.broadcastUpdate()
}

// switchSpeaker moves the call's playback to the named output device.
func (c *callSession) switchSpeaker(device string) error {
	c.mu.Lock()
	playout := c.playout
	c.mu.Unlock()
	if playout == nil {
		return nil
	}
	spk, err := call.NewSpeakerFrom(device, playout.NextFrame)
	if err != nil {
		return err
	}
	if spk.UsingDefaultInstead() {
		slog.Info("picked speaker not connected, using the default", "sid", c.sid, "device", device)
		c.broadcastNotice(fmt.Sprintf("speaker %q isn't connected - using the default", device))
	}
	c.mu.Lock()
	if c.state == callEnded || c.spk == nil {
		c.mu.Unlock()
		spk.Close()
		return nil
	}
	old := c.spk
	c.spk = spk
	c.mu.Unlock()
	old.Close()
	return nil
}

// setAudioDevices moves a call's running media to the given devices,
// reopening only what changed.
func (c *callSession) setAudioDevices(input, output string, inputChanged, outputChanged bool) error {
	c.mu.Lock()
	started := c.spk != nil
	c.mu.Unlock()
	if !started {
		return nil
	}
	if outputChanged {
		if err := c.switchSpeaker(output); err != nil {
			return fmt.Errorf("switching speaker: %w", err)
		}
	}
	if inputChanged {
		if err := c.switchMic(input); err != nil {
			return fmt.Errorf("switching microphone: %w", err)
		}
	}
	return nil
}

// playRemote feeds the peer's audio track to the call's playout. It never
// waits on playback, so packets can't back up behind a slow speaker into
// pion's receive buffer and play seconds late. Packets arriving before
// startMedia are dropped.
func (c *callSession) playRemote(track *webrtc.TrackRemote) {
	for {
		select {
		case <-c.done:
			return
		default:
		}

		packet, _, err := track.ReadRTP()
		if err != nil {
			return // track ended, or the connection went away
		}
		c.heard()
		// The peer's keypad tones (RFC 4733) come on the same stream.
		if len(packet.Payload) == 0 || !strings.EqualFold(track.Codec().MimeType, webrtc.MimeTypeOpus) {
			continue
		}

		c.mu.Lock()
		playout := c.playout
		c.mu.Unlock()
		if playout != nil {
			playout.Push(packet.SequenceNumber, packet.Timestamp, packet.Payload)
		}
	}
}

// currentState returns c.state under lock.
func (c *callSession) currentState() callState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

// startVideoShare adds a video track and offers it with a XEP-0166
// content-add. Capture starts once the peer accepts (applyContentAccept), so
// the m-line is never negotiated idle (see call.NewPeerConnection). Already
// sending, or offering, it switches the source (switchVideoSource). Our
// video gets its own content and mid, apart from any the peer sends us.
func (c *callSession) startVideoShare(useCamera bool) error {
	c.mu.Lock()
	if c.pendingShare {
		// Capture hasn't started yet - beginScreenShareCapture reads the
		// source once the peer's content-accept lands.
		c.videoUseCamera = useCamera
		c.mu.Unlock()
		c.broadcastUpdate()
		return nil
	}
	if c.sharing {
		pc, same := c.pc, c.videoUseCamera == useCamera
		c.mu.Unlock()
		if !same && pc != nil {
			c.switchVideoSource(pc, useCamera)
		}
		return nil
	}
	pc, state, remote, negotiated := c.pc, c.state, c.remoteJID, c.videoNegotiated
	c.videoUseCamera = useCamera
	c.mu.Unlock()
	if pc == nil || state != callConnected {
		return fmt.Errorf("call is not connected")
	}
	if negotiated {
		slog.Debug("screen share: resuming on the negotiated video content", "sid", c.sid, "camera", useCamera)
		c.sendVideoMute(context.Background(), false)
		c.beginScreenShareCapture(pc)
		return nil
	}

	slog.Debug("screen share: starting", "sid", c.sid, "camera", useCamera)
	if err := pc.AddVideoTrack(); err != nil {
		return fmt.Errorf("adding video track: %w", err)
	}
	offer, err := pc.CreateOffer()
	if err != nil {
		return fmt.Errorf("creating content-add offer: %w", err)
	}

	contents, err := jingleContentsFromSDP(offer, !c.incoming)
	if err != nil {
		return fmt.Errorf("building content-add: %w", err)
	}
	// By mid, not kind: the peer's own video content may exist already, and
	// re-announcing it makes peers end the call (see VideoMid).
	videoMid := pc.VideoMid()
	var videoContent xmpp.JingleContent
	var ok bool
	for _, ct := range contents {
		if ct.Description != nil && ct.Description.Media == "video" && ct.Name == videoMid {
			videoContent, ok = ct, true
			break
		}
	}
	if !ok {
		return fmt.Errorf("no video content in renegotiation offer")
	}
	videoContent.Creator = c.role()
	slog.Debug("screen share: sending content-add", "sid", c.sid, "to", remote, "content_name", videoContent.Name, "payload_types", len(videoContent.Description.PayloadTypes))

	c.mu.Lock()
	c.pendingShare = true
	c.pendingShareContent = videoContent
	c.setCreatorLocked(videoContent.Name, videoContent.Creator)
	group := bundleGroup(contentNames(append(append([]xmpp.JingleContent(nil), c.remoteContents...), videoContent)))
	c.mu.Unlock()
	c.broadcastUpdate()

	if err := c.conn().SendContentAdd(context.Background(), remote, c.sid, videoContent, group); err != nil {
		c.mu.Lock()
		c.pendingShare = false
		c.mu.Unlock()
		c.settlePendingOffer()
		c.broadcastUpdate()
		return fmt.Errorf("sending content-add: %w", err)
	}
	return nil
}

// applyContentAdd accepts a peer's new content, typically their video: the
// full offer (merged onto remoteContents) is applied and answered with
// content-accept. With no local track, pion answers recvonly. One it can't
// take gets a content-reject (XEP-0166 §7.2.2).
func (c *callSession) applyContentAdd(ctx context.Context, jingle xmpp.JingleIQ) {
	var err error
	cond := xmpp.ReasonFailedApplication
	if slices.ContainsFunc(jingle.Contents, func(ct xmpp.JingleContent) bool { return ct.Description == nil }) {
		cond, err = xmpp.ReasonUnsupportedApps, fmt.Errorf("not an RTP session")
	} else if slices.ContainsFunc(jingle.Contents, func(ct xmpp.JingleContent) bool { return ct.Description.Media != "video" }) {
		// The call has its audio. Before any of it is applied: what's
		// rejected mustn't stay part of the session.
		err = fmt.Errorf("not video")
	} else {
		err = c.acceptContentAdd(ctx, jingle)
	}
	if err == nil {
		return
	}
	slog.Warn("rejecting content-add", "sid", c.sid, "reason", cond, "err", err)
	c.mu.Lock()
	remote := c.remoteJID
	c.mu.Unlock()
	if err := c.conn().SendContentReject(ctx, remote, c.sid, jingle.Contents, &xmpp.JingleReason{Condition: cond}); err != nil {
		slog.Warn("sending content-reject", "sid", c.sid, "err", err)
	}
}

// acceptContentAdd takes the peer's video content-add, answering it with a
// content-accept.
func (c *callSession) acceptContentAdd(ctx context.Context, jingle xmpp.JingleIQ) error {
	slog.Debug("screen share: received content-add", "sid", c.sid, "contents", len(jingle.Contents))
	c.mu.Lock()
	pc, remote, merged := c.pc, c.remoteJID, append(append([]xmpp.JingleContent(nil), c.remoteContents...), jingle.Contents...)
	group := jingle.Group
	if group == nil {
		group = groupWith(c.remoteGroup, jingle.Contents)
	}
	c.mu.Unlock()
	if pc == nil {
		return fmt.Errorf("no peer connection")
	}

	offer, err := sdpFromJingle(merged, group, webrtc.SDPTypeOffer, c.incoming)
	if err != nil {
		return fmt.Errorf("parsing: %w", err)
	}
	if err := pc.SetRemoteDescription(offer); err != nil {
		return fmt.Errorf("applying: %w", err)
	}

	c.mu.Lock()
	c.remoteContents = merged
	c.remoteGroup = group
	for _, ct := range jingle.Contents {
		creator := ct.Creator
		if creator == "" {
			creator = c.peerRole()
		}
		c.setCreatorLocked(ct.Name, creator)
	}
	c.mu.Unlock()

	answer, err := pc.CreateAnswer()
	if err != nil {
		return fmt.Errorf("answering: %w", err)
	}

	answerContents, err := jingleContentsFromSDP(answer, !c.incoming)
	if err != nil {
		return fmt.Errorf("building content-accept: %w", err)
	}
	videoAnswer, ok := firstContentOfKind(answerContents, "video")
	if !ok {
		return fmt.Errorf("no video content in the answer")
	}
	// Echo the peer's content name so both ends agree on the mid, and its
	// creator: the content is theirs.
	if in, ok := firstContentOfKind(jingle.Contents, "video"); ok && in.Name != "" {
		videoAnswer.Name = in.Name
	}
	videoAnswer.Creator = c.creator(videoAnswer.Name)
	videoAnswer = answerOffered([]xmpp.JingleContent{videoAnswer}, jingle.Contents)[0]
	// The whole group it joins, as XEP-0338 asks of a content-accept.
	var acceptGroup *xmpp.JingleGroup
	if group != nil {
		acceptGroup = bundleGroup(contentNames(merged))
	}
	if err := c.conn().SendContentAccept(ctx, remote, c.sid, videoAnswer, acceptGroup); err != nil {
		slog.Warn("sending content-accept", "sid", c.sid, "err", err)
		return nil
	}
	slog.Debug("screen share: content-accept sent, waiting for remote video track", "sid", c.sid, "content_name", videoAnswer.Name)
	slog.Debug("screen share: transceiver state after content-add", "sid", c.sid, "transceivers", pc.DebugTransceivers())
	return nil
}

// applyContentReject handles the peer turning down our video content-add,
// as Conversations does in a call that already has video. pion can't roll
// our offer back, so it's settled with an answer of our own making that
// takes the content as senders=none, as Conversations does: the call is
// back to stable, and sharing can be offered again.
func (c *callSession) applyContentReject() {
	c.mu.Lock()
	pending, useCamera := c.pendingShare, c.videoUseCamera
	c.pendingShare = false
	c.mu.Unlock()
	if !pending {
		slog.Debug("screen share: content-reject but no share was pending, ignoring", "sid", c.sid)
		return
	}
	slog.Debug("screen share: peer rejected our content-add", "sid", c.sid)
	c.settlePendingOffer()
	c.broadcastUpdate()
	c.broadcastNotice(fmt.Sprintf("they declined your %s", videoSourceLabel(useCamera)))
}

// settlePendingOffer has pion done with the video content we offered and
// nobody will accept any more, rejected or withdrawn: with an offer still
// waiting, it takes none of the peer's.
func (c *callSession) settlePendingOffer() {
	c.mu.Lock()
	pc, offered, remoteContents := c.pc, c.pendingShareContent, slices.Clone(c.remoteContents)
	c.mu.Unlock()
	if pc == nil {
		return
	}
	if err := settleRejectedContent(pc, remoteContents, offered, c.incoming); err != nil {
		slog.Warn("screen share: settling a content-add not accepted", "sid", c.sid, "err", err)
	}
}

// settleRejectedContent answers our pending offer with the peer's
// negotiated contents plus offered, rejected, as senders=none on the peer's
// transport (bundled, it's the same for every content).
func settleRejectedContent(pc *call.PeerConnection, remoteContents []xmpp.JingleContent, offered xmpp.JingleContent, incoming bool) error {
	var transport *xmpp.ICEUDPTransport
	for _, rc := range remoteContents {
		if rc.Transport != nil && rc.Transport.Fingerprint != nil {
			t := *rc.Transport
			t.Candidates = nil
			transport = &t
			break
		}
	}
	if transport == nil || offered.Description == nil {
		return fmt.Errorf("nothing to answer the rejected content with")
	}
	desc := *offered.Description
	desc.Sources = nil
	rejected := xmpp.JingleContent{Creator: offered.Creator, Name: offered.Name, Senders: "none", Description: &desc, Transport: transport}
	merged := append(append([]xmpp.JingleContent(nil), remoteContents...), rejected)
	answer, err := sdpFromJingleContents(merged, webrtc.SDPTypeAnswer, incoming)
	if err != nil {
		return err
	}
	return pc.SetRemoteDescription(answer)
}

// applyContentAccept applies the peer's answer to our content-add and starts
// capture (see beginScreenShareCapture).
func (c *callSession) applyContentAccept(ctx context.Context, jingle xmpp.JingleIQ) {
	slog.Debug("screen share: received content-accept", "sid", c.sid, "contents", len(jingle.Contents))
	c.mu.Lock()
	if !c.pendingShare {
		c.mu.Unlock()
		slog.Debug("screen share: content-accept but no share was pending, ignoring", "sid", c.sid)
		return
	}
	// Only an answer to the content we offered completes it (XEP-0338
	// §2.1).
	offered := c.pendingShareContent.Name
	if !slices.ContainsFunc(jingle.Contents, func(ct xmpp.JingleContent) bool { return ct.Name == offered }) {
		c.mu.Unlock()
		slog.Warn("content-accept for a content we didn't offer, ignoring", "sid", c.sid, "offered", offered)
		return
	}
	pc, merged := c.pc, append(append([]xmpp.JingleContent(nil), c.remoteContents...), jingle.Contents...)
	group := jingle.Group
	if group == nil {
		group = groupWith(c.remoteGroup, jingle.Contents)
	}
	c.mu.Unlock()
	if pc == nil {
		return
	}

	answer, err := sdpFromJingle(merged, group, webrtc.SDPTypeAnswer, c.incoming)
	if err != nil {
		slog.Warn("parsing content-accept", "sid", c.sid, "err", err)
		return
	}
	if err := pc.SetRemoteDescription(answer); err != nil {
		slog.Warn("applying content-accept", "sid", c.sid, "err", err)
		return
	}

	c.mu.Lock()
	c.remoteContents = merged
	c.remoteGroup = group
	c.pendingShare = false
	c.videoNegotiated = true
	c.mu.Unlock()

	slog.Debug("screen share: content-add negotiation complete, starting capture", "sid", c.sid)
	slog.Debug("screen share: transceiver state after content-accept", "sid", c.sid, "transceivers", pc.DebugTransceivers())
	c.beginScreenShareCapture(pc)
}

// videoSourceCamera/videoSourceScreen are ui.CallStateMsg.Video's values.
const (
	videoSourceCamera = "camera"
	videoSourceScreen = "screen"
)

// videoSourceLabel names a video source in messages shown to the user.
func videoSourceLabel(useCamera bool) string {
	if useCamera {
		return "camera"
	}
	return "screen share"
}

// defaultCameraDevice is the camera kage uses; there's no picking another.
const defaultCameraDevice = "/dev/video0"

// newVideoSource starts capturing the camera or the screen; replaced in
// tests.
var newVideoSource = func(useCamera bool, quality call.VideoQuality, codec call.VideoCodec) (call.VideoSource, error) {
	if useCamera {
		return call.NewCamera(defaultCameraDevice, quality, codec, currentVideoArgs())
	}
	return call.NewScreenShare(currentScreenRecorder(), quality, codec, currentVideoArgs())
}

// beginScreenShareCapture starts capturing the screen or camera onto the
// negotiated video track.
func (c *callSession) beginScreenShareCapture(pc *call.PeerConnection) {
	c.captureVideo(pc, false)
}

// captureVideo is beginScreenShareCapture, or with resume the next capture
// of a share going on, unless that has been stopped meanwhile.
func (c *callSession) captureVideo(pc *call.PeerConnection, resume bool) {
	c.mu.Lock()
	useCamera := c.videoUseCamera
	c.mu.Unlock()

	c.mu.Lock()
	quality := c.videoAdapter().Current()
	c.mu.Unlock()
	// What the peer took: VP8 if it has no H.264.
	codec := pc.VideoCodec()
	share, err := newVideoSource(useCamera, quality, codec)
	if err != nil {
		slog.Warn("starting video capture", "sid", c.sid, "camera", useCamera, "err", err)
		c.stopScreenShare()
		c.sendVideoMute(context.Background(), true)
		c.broadcastNotice(fmt.Sprintf("couldn't start %s: %v", videoSourceLabel(useCamera), err))
		return
	}
	slog.Debug("screen share: capture started", "sid", c.sid, "camera", useCamera, "vp8", codec == call.VideoCodecVP8, "video_sender_ssrc", pc.VideoSenderSSRC())

	c.mu.Lock()
	if c.state == callEnded || resume && !c.sharing {
		// Over while the capture started: nothing else would stop it.
		c.mu.Unlock()
		share.Stop()
		return
	}
	c.videoSource = share
	c.sharing = true
	c.mu.Unlock()
	c.syncDesktopAudio()

	go recoverAndLog(c.sid, "screenShareCapture", func() {
		err := share.Run(func(frame []byte, sinceLast time.Duration) error {
			c.mu.Lock()
			held := c.held
			c.mu.Unlock()
			if held {
				return nil
			}
			return pc.WriteVideoSample(frame, sinceLast)
		})
		if err != nil {
			slog.Warn("screen share capture ended", "sid", c.sid, "err", err)
		}
		c.mu.Lock()
		stillOurs := c.videoSource == share
		c.mu.Unlock()
		if stillOurs {
			// Capture stopped by itself (the screen picker was closed, ...):
			// to the peer that's a stop like any other.
			c.withdrawVideoShare(context.Background())
			if err != nil {
				c.broadcastNotice(fmt.Sprintf("%s stopped: %v", videoSourceLabel(useCamera), err))
			}
		}
	})

	c.broadcastUpdate()
}

// switchVideoSource swaps camera and screen on our video track without
// renegotiating: both are the same H.264 stream, so the peer just sees a
// new keyframe.
func (c *callSession) switchVideoSource(pc *call.PeerConnection, useCamera bool) {
	c.mu.Lock()
	old := c.videoSource
	// Cleared before Stop, so the old capture's exit doesn't read as the
	// source dying and withdraw the content.
	c.videoSource = nil
	c.videoUseCamera = useCamera
	c.mu.Unlock()
	slog.Debug("screen share: switching source", "sid", c.sid, "camera", useCamera)
	if old != nil {
		old.Stop()
	}
	c.captureVideo(pc, true)
}

// reopenRemoteVideo brings back the peer's video window after it was closed
// by hand, by asking for a keyframe for playRemoteVideo to reopen it on.
func (c *callSession) reopenRemoteVideo() error {
	c.mu.Lock()
	pc, track := c.pc, c.remoteVideoTrack
	if pc != nil && track != nil {
		c.viewerDismissed = false
	}
	c.mu.Unlock()
	if pc == nil || track == nil {
		return fmt.Errorf("no active incoming video to reopen")
	}
	return pc.SendPLI(track.SSRC())
}

// stopScreenShare stops the capture, if any, without telling the peer; see
// withdrawVideoShare for that.
func (c *callSession) stopScreenShare() {
	c.mu.Lock()
	share := c.videoSource
	c.videoSource = nil
	c.sharing = false
	c.mu.Unlock()
	if share != nil {
		share.Stop()
	}
	c.syncDesktopAudio()
	c.broadcastUpdate()
}

// withdrawVideoShare stops our video and tells the peer, or its viewer
// would sit on the last frame. A content-add not accepted yet is retracted
// with a content-remove; an accepted content stays, with a XEP-0167
// <mute/> naming it: Conversations only takes a content-remove as a
// retraction and ends the call on any other.
func (c *callSession) withdrawVideoShare(ctx context.Context) {
	c.mu.Lock()
	sharing, pending := c.sharing, c.pendingShare
	// Cleared here too so a stop pressed while the content-add is still in
	// flight can't have a late content-accept start the capture anyway.
	c.pendingShare = false
	c.mu.Unlock()
	if !sharing && !pending {
		return
	}

	c.stopScreenShare()
	if pending {
		c.removeVideoContent(ctx)
		c.settlePendingOffer()
		return
	}
	c.sendVideoMute(ctx, true)
}

// role is our side of the Jingle session, as a content creator: the caller
// is its initiator.
func (c *callSession) role() string {
	if c.incoming {
		return "responder"
	}
	return "initiator"
}

// peerRole is the peer's side of the Jingle session, as role is ours.
func (c *callSession) peerRole() string {
	if c.incoming {
		return "initiator"
	}
	return "responder"
}

// creator is who created the session's content name (XEP-0166): whoever
// added it, or the initiator for those the session started with.
func (c *callSession) creator(name string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if creator, ok := c.addedBy[name]; ok {
		return creator
	}
	return "initiator"
}

func (c *callSession) setCreatorLocked(name, creator string) {
	if c.addedBy == nil {
		c.addedBy = map[string]string{}
	}
	c.addedBy[name] = creator
}

// sendVideoMute tells the peer we stopped, or resumed, sending on our video
// content.
func (c *callSession) sendVideoMute(ctx context.Context, muted bool) {
	c.mu.Lock()
	remote, videoMid := c.remoteJID, ""
	if c.pc != nil {
		videoMid = c.pc.VideoMid()
	}
	c.mu.Unlock()
	if videoMid == "" || remote == "" {
		return
	}
	info := xmpp.RTPInfo{Creator: c.creator(videoMid), Name: videoMid}
	if err := c.conn().SendMute(ctx, remote, c.sid, info, muted); err != nil {
		slog.Warn("sending video mute", "sid", c.sid, "muted", muted, "err", err)
	}
}

// removeVideoContent sends the content-remove retracting our video
// content-add and drops it from remoteContents, or sharing again would
// answer two m-lines for one mid.
func (c *callSession) removeVideoContent(ctx context.Context) {
	c.mu.Lock()
	remote, videoMid := c.remoteJID, ""
	if c.pc != nil {
		videoMid = c.pc.VideoMid()
	}
	c.mu.Unlock()
	if videoMid == "" || remote == "" {
		return
	}
	slog.Debug("screen share: withdrawing video content", "sid", c.sid, "content", videoMid)
	remove := xmpp.JingleContent{Creator: c.creator(videoMid), Name: videoMid}
	if err := c.conn().SendContentRemove(ctx, remote, c.sid, remove); err != nil {
		slog.Warn("withdrawing video content", "sid", c.sid, "err", err)
	}

	c.mu.Lock()
	for i, rc := range c.remoteContents {
		if rc.Name == videoMid {
			c.remoteContents = append(c.remoteContents[:i], c.remoteContents[i+1:]...)
			break
		}
	}
	c.remoteGroup = groupWithout(c.remoteGroup, videoMid)
	c.mu.Unlock()
}

// clearRemoteVideoViewer forgets the mpv window playRemoteVideo registered,
// without closing it - for the paths that just closed it themselves.
func (c *callSession) clearRemoteVideoViewer() {
	c.mu.Lock()
	c.remoteVideoViewer = nil
	c.mu.Unlock()
}

// applyContentRemove handles the peer withdrawing a content: its video window
// closes and the content is forgotten, so re-adding the mid works. The call
// goes on unless no content is left, which ends it (XEP-0166 §7.2.5). Our
// own video content removed stops our video.
func (c *callSession) applyContentRemove(ctx context.Context, jingle xmpp.JingleIQ) {
	for _, req := range jingle.Contents {
		if req.Name == "" {
			continue
		}
		c.mu.Lock()
		ours := c.pc != nil && (c.sharing || c.pendingShare) && c.pc.VideoMid() == req.Name
		unanswered := ours && c.pendingShare
		if ours {
			c.pendingShare = false
		}
		found, wasVideo := false, false
		for i, rc := range c.remoteContents {
			if rc.Name == req.Name {
				found = true
				wasVideo = rc.Description != nil && rc.Description.Media == "video"
				c.remoteContents = append(c.remoteContents[:i], c.remoteContents[i+1:]...)
				break
			}
		}
		c.remoteGroup = groupWithout(c.remoteGroup, req.Name)
		c.mu.Unlock()
		if ours {
			// No sending on a removed content.
			slog.Debug("screen share: peer removed our video content", "sid", c.sid, "content", req.Name)
			c.stopScreenShare()
			if unanswered {
				c.settlePendingOffer()
			}
		}
		if !found {
			continue
		}
		slog.Debug("screen share: peer withdrew content", "sid", c.sid, "content", req.Name, "video", wasVideo)
		if wasVideo {
			c.closeRemoteVideo()
		}
	}
	c.mu.Lock()
	empty := len(c.remoteContents) == 0
	c.mu.Unlock()
	if empty {
		// A session with no content is void (XEP-0166 §7.2.5).
		c.terminate(ctx, xmpp.ReasonSuccess)
		c.end(ctx, "ended", "peer removed every content")
	}
}

// applyPeerMute takes the peer's XEP-0167 <mute/> or <unmute/> of content
// name: of its audio, or with no name, of everything. A video one is
// applyVideoMute's.
func (c *callSession) applyPeerMute(name string, muted bool) {
	c.mu.Lock()
	audio := name == ""
	for _, rc := range c.remoteContents {
		if rc.Name == name && rc.Description != nil && rc.Description.Media == "audio" {
			audio = true
			break
		}
	}
	changed := audio && c.peerMuted != muted
	if changed {
		c.peerMuted = muted
	}
	c.mu.Unlock()
	if changed {
		c.broadcastUpdate()
	}
}

// applyHold takes the peer putting the call on hold or taking it off: held,
// we send nothing but keep playing what it sends (XEP-0167 §8.2).
func (c *callSession) applyHold(held bool) {
	c.mu.Lock()
	changed := c.held != held
	c.held = held
	c.mu.Unlock()
	if changed {
		c.broadcastUpdate()
	}
}

// applyVideoMute handles the peer's XEP-0167 <mute/> for one of its video
// contents, or with no name, of everything (§8.3): it stopped sending, so
// its window closes like on a content-remove, and reopens once it sends
// again.
func (c *callSession) applyVideoMute(name string) {
	c.mu.Lock()
	video := false
	for _, rc := range c.remoteContents {
		if (name == "" || rc.Name == name) && rc.Description != nil && rc.Description.Media == "video" {
			video = true
			break
		}
	}
	c.mu.Unlock()
	if !video {
		return
	}
	slog.Debug("screen share: peer muted video", "sid", c.sid, "content", name)
	c.closeRemoteVideo()
}

// closeRemoteVideo closes the peer's video window because its stream
// stopped. A later stream is worth showing, even if this one's window had
// been closed by hand.
func (c *callSession) closeRemoteVideo() {
	c.mu.Lock()
	viewer := c.remoteVideoViewer
	c.remoteVideoViewer = nil
	c.remoteVideo, c.viewerDismissed = false, false
	c.mu.Unlock()
	if viewer != nil {
		viewer.Close()
	}
	c.broadcastUpdate()
}

// playRemoteVideo shows the peer's video track in a window (see
// call.ScreenViewer). The window only opens on the first keyframe, so a
// negotiated but silent track shows nothing.
func (c *callSession) playRemoteVideo(pc *call.PeerConnection, track *webrtc.TrackRemote) {
	slog.Debug("screen share: remote video track registered, waiting for packets", "sid", c.sid, "track_id", track.ID(), "ssrc", track.SSRC())

	c.mu.Lock()
	c.remoteVideoTrack = track
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		wasActive := c.remoteVideo
		c.remoteVideo = false
		c.remoteVideoTrack = nil
		c.mu.Unlock()
		if wasActive {
			c.broadcastUpdate()
		}
	}()

	// The sender likely encoded its keyframe before this track existed here,
	// so ask for one (see SendPLI), a few times in case one is lost early.
	for _, delay := range []time.Duration{0, 2 * time.Second, 5 * time.Second} {
		time.AfterFunc(delay, func() {
			if err := pc.SendPLI(track.SSRC()); err != nil {
				slog.Debug("screen share: sending PLI failed", "sid", c.sid, "err", err)
				return
			}
			slog.Debug("screen share: PLI sent", "sid", c.sid)
		})
	}

	// track.Codec() is only known after the first packet: OnTrack fires
	// before it (SetFireOnTrackBeforeFirstRTP, see NewPeerConnection).
	var firstPacket *rtp.Packet
	for firstPacket == nil {
		select {
		case <-c.done:
			return
		default:
		}
		packet, _, err := track.ReadRTP()
		if err != nil {
			slog.Debug("screen share: reading remote video RTP ended before any codec was known", "sid", c.sid, "err", err)
			return
		}
		firstPacket = packet
	}

	// The peer may send VP8 rather than H.264; the wrong depacketizer
	// fails silently.
	mimeType := strings.ToLower(track.Codec().RTPCodecCapability.MimeType)
	var depacketizer rtp.Depacketizer
	var videoCodec call.VideoCodec
	switch mimeType {
	case strings.ToLower(webrtc.MimeTypeVP8):
		depacketizer = &codecs.VP8Packet{}
		videoCodec = call.VideoCodecVP8
	case strings.ToLower(webrtc.MimeTypeH264):
		depacketizer = &codecs.H264Packet{}
		videoCodec = call.VideoCodecH264
	default:
		slog.Warn("screen share: remote video track has an unsupported codec, not viewing it", "sid", c.sid, "mime_type", mimeType)
		c.broadcastNotice(fmt.Sprintf("can't show their video: unsupported codec %s", mimeType))
		return
	}
	slog.Debug("screen share: first remote video RTP packet received", "sid", c.sid, "seq", firstPacket.SequenceNumber, "payload_type", firstPacket.PayloadType, "codec", mimeType, "bytes", len(firstPacket.Payload))

	// maxLate, in packets, must hold a whole keyframe (100+ packets), or
	// every keyframe is dropped. The time cap keeps a lost packet from
	// stalling playback.
	sb := samplebuilder.New(1000, depacketizer, 90000, samplebuilder.WithMaxTimeDelay(500*time.Millisecond))
	sb.Push(firstPacket)
	var viewer *call.ScreenViewer
	packets, samples := 1, 0
	sawKeyframe := false
	defer func() {
		if viewer != nil {
			viewer.Close()
		}
		c.clearRemoteVideoViewer()
	}()
	for {
		for {
			sample := sb.Pop()
			if sample == nil {
				break
			}
			samples++
			if viewer != nil {
				c.mu.Lock()
				closed := c.remoteVideoViewer != viewer
				c.mu.Unlock()
				if closed {
					// By closeRemoteVideo: the stream resumes with a
					// keyframe, possibly this one, for a new window.
					viewer, sawKeyframe = nil, false
				}
			}
			if call.IsKeyframe(videoCodec, sample.Data) && !sawKeyframe {
				sawKeyframe = true
				slog.Debug("screen share: first keyframe assembled", "sid", c.sid, "sample", samples, "bytes", len(sample.Data))
				c.mu.Lock()
				wasActive := c.remoteVideo
				c.remoteVideo = true
				c.mu.Unlock()
				if !wasActive {
					c.broadcastUpdate()
				}
			}
			if samples == 1 || samples%60 == 0 {
				slog.Debug("screen share: assembled sample", "sid", c.sid, "sample", samples, "bytes", len(sample.Data), "saw_keyframe", sawKeyframe)
			}
			if viewer == nil {
				// A new viewer needs a keyframe to show anything.
				if !sawKeyframe {
					continue
				}
				c.mu.Lock()
				dismissed := c.viewerDismissed
				c.mu.Unlock()
				if dismissed {
					continue
				}
				v, err := call.NewScreenViewer(c.peer+" — video", videoCodec, func() {
					if err := pc.SendPLI(track.SSRC()); err != nil {
						slog.Debug("screen share: sending PLI failed", "sid", c.sid, "err", err)
					}
				})
				if err != nil {
					slog.Warn("starting screen share viewer", "sid", c.sid, "err", err)
					c.broadcastNotice(fmt.Sprintf("can't show their video: %v", err))
					return
				}
				viewer = v
				c.mu.Lock()
				c.remoteVideoViewer = v
				c.mu.Unlock()
				slog.Debug("screen share: mpv viewer launched", "sid", c.sid)
				c.broadcastUpdate()
			}
			if err := viewer.WriteFrame(sample.Data); err != nil {
				// The window was closed by hand: keep draining the track,
				// without reopening it until reopenRemoteVideo.
				slog.Debug("screen share: writing to mpv failed, closing viewer", "sid", c.sid, "err", err)
				viewer.Close()
				c.mu.Lock()
				dismissed := c.remoteVideoViewer == viewer
				if dismissed {
					c.remoteVideoViewer = nil
					c.viewerDismissed = true
				}
				c.mu.Unlock()
				viewer = nil
				sawKeyframe = false
				if dismissed {
					c.broadcastUpdate()
				}
				continue
			}
		}

		select {
		case <-c.done:
			return
		default:
		}

		packet, _, err := track.ReadRTP()
		if err != nil {
			slog.Debug("screen share: reading remote video RTP ended", "sid", c.sid, "packets", packets, "samples", samples, "saw_keyframe", sawKeyframe, "err", err)
			return // track ended, or the connection went away
		}
		packets++
		sb.Push(packet)
	}
}

// --- setup timeouts -----------------------------------------------------

// ringTimeout bounds how long a call rings unanswered, setupTimeout how long
// an answered one takes to connect. A peer whose client died without its
// server noticing (no unavailable presence yet, a stream-management session
// held open) never sends what would end the call.
var (
	ringTimeout  = 60 * time.Second
	setupTimeout = 30 * time.Second
)

// setupPhase groups the states a call waits in before connecting: a call
// moving from proposing to ringing-remote is still waiting on the same answer.
func setupPhase(s callState) int {
	switch s {
	case callProposing, callRingingRemote, callRingingLocal:
		return 1
	case callNegotiating:
		return 2
	}
	return 0
}

// watchSetup ends c, telling the peer, if it stays in a setup phase past its
// limit.
func (c *callSession) watchSetup() {
	limits := map[int]time.Duration{1: ringTimeout, 2: setupTimeout}
	go recoverAndLog(c.sid, "watchSetup", func() {
		for {
			phase := setupPhase(c.currentState())
			if phase == 0 {
				return
			}
			t := time.NewTimer(limits[phase])
			select {
			case <-c.done:
				t.Stop()
				return
			case <-t.C:
			}
			if state := c.currentState(); setupPhase(state) == phase {
				c.setupTimedOut(state)
				return
			}
		}
	})
}

// setupTimedOut gives up on a call stuck in state.
func (c *callSession) setupTimedOut(state callState) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	slog.Info("call setup timed out", "sid", c.sid, "peer", c.peer, "state", state.String())
	switch state {
	case callProposing, callRingingRemote:
		c.retractFromAllRinging(ctx)
		c.end(ctx, "ended", "no answer")
	case callRingingLocal:
		// Left to ring out at the caller, as a missed call rather than a
		// decline - but a call with no XEP-0353 has its session to end.
		c.terminate(ctx, xmpp.ReasonTimeout)
		c.end(ctx, "ended", "no answer")
	default:
		c.terminate(ctx, xmpp.ReasonTimeout)
		c.end(ctx, "failed", "connection timed out")
	}
}

// --- teardown -----------------------------------------------------------

// end tears the call down once and tells the TUI why. A session not
// terminated yet is, with success or, for a failed call, general-error;
// callers with a better reason terminate first (see fail).
func (c *callSession) end(ctx context.Context, state, reason string) {
	c.closeOnce.Do(func() {
		close(c.done)
		c.stopRing()

		c.mu.Lock()
		slog.Debug("call ending", "sid", c.sid, "prior_state", c.state.String(), "new_state", state, "reason", reason, "was_sharing", c.sharing)
		if state == "failed" {
			slog.Warn("call failed", "sid", c.sid, "peer", c.peer, "prior_state", c.state.String(), "reason", reason)
		}
		c.state = callEnded
		pc, mic, spk, share, desktop := c.pc, c.mic, c.spk, c.videoSource, c.desktop
		c.pc, c.mic, c.spk, c.enc, c.playout = nil, nil, nil, nil, nil
		c.micStop, c.micDone, c.desktop = nil, nil, nil
		c.videoSource, c.sharing = nil, false
		if c.disconnectTimer != nil {
			c.disconnectTimer.Stop()
			c.disconnectTimer = nil
		}
		if c.recoveryTimer != nil {
			c.recoveryTimer.Stop()
			c.recoveryTimer = nil
		}
		c.mu.Unlock()

		c.stopQualitySampler()

		if share != nil {
			share.Stop()
		}
		if desktop != nil {
			desktop.Close()
		}
		if mic != nil {
			mic.Close()
		}
		if spk != nil {
			spk.Close()
		}
		if pc != nil {
			if err := pc.Close(); err != nil {
				slog.Warn("closing call peer connection", "sid", c.sid, "err", err)
			}
		}

		c.mu.Lock()
		quiet := c.quiet
		c.mu.Unlock()
		if quiet {
			c.sess.clearCall(c)
			return
		}
		cond := xmpp.ReasonSuccess
		if state == "failed" {
			cond = xmpp.ReasonGeneralError
		}
		tctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		c.terminate(tctx, cond)
		cancel()
		c.sendFinish(state)
		c.sess.clearCall(c)
		broadcast(c.srv, ui.CallStateMsg{
			AccountIdx: c.accountIdx, Peer: c.peer, SID: c.sid, State: state, Reason: reason,
		})

		c.logCall(state, reason)
	})
}

// terminate sends the session's session-terminate with reason cond, if
// there's a session that hasn't been terminated (see session).
func (c *callSession) terminate(ctx context.Context, cond string) {
	remote, ok := c.claimTerminate()
	if !ok {
		return
	}
	if err := c.conn().SendSessionTerminate(ctx, remote, c.sid, &xmpp.JingleReason{Condition: cond}); err != nil {
		slog.Warn("terminating jingle session", "sid", c.sid, "reason", cond, "err", err)
	}
}

// claimTerminate is the full JID to send the session's session-terminate
// to, false if there's no session or it's terminated already. Once true,
// it's false from then on.
func (c *callSession) claimTerminate() (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.session || c.terminated || c.remoteJID == "" {
		return "", false
	}
	c.terminated = true
	return c.remoteJID, true
}

// markTerminated records the session as over at the peer's end, so end
// doesn't terminate it.
func (c *callSession) markTerminated() {
	c.mu.Lock()
	c.terminated = true
	c.mu.Unlock()
}

// fail ends the call as failed, terminating its session with reason cond.
func (c *callSession) fail(ctx context.Context, cond, reason string) {
	c.terminate(ctx, cond)
	c.end(ctx, "failed", reason)
}

// endQuietly ends a call replaced by another (see quiet).
func (c *callSession) endQuietly(ctx context.Context) {
	c.mu.Lock()
	c.quiet = true
	c.mu.Unlock()
	c.end(ctx, "ended", "replaced")
}

// sendFinish tells the peer device how a call that got as far as
// <proceed/> ended (XEP-0353 §3.7), whichever side ended it.
func (c *callSession) sendFinish(state string) {
	c.mu.Lock()
	proceeded, remote := c.proceeded, c.remoteJID
	c.mu.Unlock()
	if !proceeded || remote == "" || c.conn() == nil {
		return
	}
	reason := xmpp.JingleReason{Condition: xmpp.ReasonSuccess}
	if state == "failed" {
		reason.Condition = xmpp.ReasonConnectivityError
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.conn().FinishCall(ctx, remote, c.sid, reason); err != nil {
		slog.Warn("sending call finish", "sid", c.sid, "err", err)
	}
}

// callOutcome is a finished call's log outcome: "answered" if media ever
// started, "elsewhere" if another of our devices answered it, "busy" if
// the callee was, else
// "failed", "declined" or, for anything else that never connected,
// "missed". reason is what end() was given.
func callOutcome(state, reason string, mediaStarted bool) string {
	switch {
	case mediaStarted:
		return "answered"
	case reason == reasonAnsweredElsewhere:
		return "elsewhere"
	case reason == reasonBusy:
		return "busy"
	case state == "failed":
		return "failed"
	case reason == "declined":
		return "declined"
	default:
		return "missed"
	}
}

// logCall stores the finished call as a call-log row in the peer's chat and
// broadcasts it like an incoming message. Runs from end().
func (c *callSession) logCall(state, reason string) {
	c.mu.Lock()
	mediaStarted := c.mediaStarted
	connectedAt := c.connectedAt
	incoming := c.incoming
	c.mu.Unlock()

	outcome := callOutcome(state, reason, mediaStarted)
	var duration time.Duration
	if outcome == "answered" && !connectedAt.IsZero() {
		duration = time.Since(connectedAt)
	}
	c.sess.logCall(c.srv, c.accountIdx, c.peer, incoming, outcome, duration, c.sess.now())
}

// logCall stores a call with peer as a call-log row in its chat, at at, and
// broadcasts it like an incoming message.
func (s *accountSession) logCall(srv *ipc.Server, accountIdx int, peer string, incoming bool, outcome string, duration time.Duration, at time.Time) {
	direction := "outgoing"
	if incoming {
		direction = "incoming"
	}
	id, err := s.db.InsertCallLog(context.Background(), storage.InsertCallLogParams{
		AccountJid:       s.account.JID,
		Delay:            at.Unix(),
		Sent:             !incoming,
		RosterJid:        nullString(peer),
		CallDirection:    nullString(direction),
		CallOutcome:      nullString(outcome),
		CallDurationSecs: sql.NullInt64{Int64: int64(duration.Seconds()), Valid: outcome == "answered"},
	})
	if err != nil {
		slog.Warn("persisting call log", "peer", peer, "err", err)
		return
	}
	broadcast(srv, ui.IncomingMessageMsg{
		AccountIdx: accountIdx,
		From:       peer,
		Message: ui.Message{
			ID:     fmt.Sprintf("call-%d", id),
			Author: peer,
			SentAt: at,
			IsMe:   !incoming,
			CallLog: &ui.CallLogInfo{
				Direction: direction,
				Outcome:   outcome,
				Duration:  duration,
			},
		},
	})
}

func (c *callSession) broadcastState(state callState, reason string) {
	c.mu.Lock()
	ev := c.stateEventLocked(state, reason)
	c.mu.Unlock()
	slog.Debug("call state broadcast", "sid", c.sid, "state", state.String(), "reason", reason, "incoming", c.incoming)
	broadcast(c.srv, ev)
}

// stateEventLocked builds the ui.CallStateMsg for state from everything else
// currently known about the call. c.mu must be held.
func (c *callSession) stateEventLocked(state callState, reason string) ui.CallStateMsg {
	video := ""
	if c.sharing || c.pendingShare {
		video = videoSourceScreen
		if c.videoUseCamera {
			video = videoSourceCamera
		}
	}
	return ui.CallStateMsg{
		AccountIdx: c.accountIdx, Peer: c.peer, SID: c.sid, State: state.String(), Reason: reason,
		Muted: c.muted, PeerMuted: c.peerMuted, Held: c.held, Quality: c.quality, Sharing: c.sharing,
		Video: video, VideoPending: c.pendingShare,
		RemoteVideo: c.remoteVideo, ViewerOpen: c.remoteVideoViewer != nil,
		DesktopAudio: c.desktop != nil, DesktopAudioEnabled: desktopAudioEnabled.Load(), DesktopAudioVolume: int(desktopAudioVolume.Load()),
		VideoQuality: currentVideoQuality().String(),
		SAS:          c.fingerprintSAS, FingerprintChanged: c.fingerprintChanged,
	}
}

// broadcastUpdate re-broadcasts the call's state after something else about
// it changed. Silent once ended, so a late goroutine can't follow end()'s
// final state with a stale one.
func (c *callSession) broadcastUpdate() {
	if state := c.currentState(); state != callEnded {
		c.broadcastState(state, "")
	}
}

// broadcastNotice is broadcastUpdate with a message for the user.
func (c *callSession) broadcastNotice(notice string) {
	c.mu.Lock()
	state := c.state
	ev := c.stateEventLocked(state, "")
	c.mu.Unlock()
	if state == callEnded {
		return
	}
	ev.Notice = notice
	broadcast(c.srv, ev)
}

// setMuted mutes or unmutes the mic and broadcasts it.
func (c *callSession) setMuted(muted bool) {
	c.mu.Lock()
	changed := c.muted != muted
	c.muted = muted
	state, remote := c.state, c.remoteJID
	// The audio content, which needn't be the bundle-tag contentName.
	audio := c.contentName
	for _, rc := range c.remoteContents {
		if rc.Description != nil && rc.Description.Media == "audio" {
			audio = rc.Name
			break
		}
	}
	c.mu.Unlock()
	c.broadcastState(state, "")
	// The peer is told (XEP-0167 §8.4), once there's a session to tell it
	// in.
	if !changed || remote == "" || c.conn() == nil || (state != callNegotiating && state != callConnected) {
		return
	}
	info := xmpp.RTPInfo{Creator: c.creator(audio), Name: audio}
	if err := c.conn().SendMute(context.Background(), remote, c.sid, info, muted); err != nil {
		slog.Warn("sending mute", "sid", c.sid, "muted", muted, "err", err)
	}
}

// startQualitySampler samples the connection's quality every
// qualitySampleInterval until stopQualitySampler, broadcasting it.
func (c *callSession) startQualitySampler() {
	c.mu.Lock()
	if c.qualityTicker != nil {
		c.mu.Unlock()
		return
	}
	ticker := time.NewTicker(qualitySampleInterval)
	done := make(chan struct{})
	c.qualityTicker = ticker
	c.qualityDone = done
	c.mu.Unlock()

	go func() {
		for {
			select {
			case <-done:
				return
			case <-c.done:
				return
			case <-ticker.C:
				c.sampleQuality()
			}
		}
	}()
}

func (c *callSession) stopQualitySampler() {
	c.mu.Lock()
	ticker, done := c.qualityTicker, c.qualityDone
	c.qualityTicker, c.qualityDone = nil, nil
	c.mu.Unlock()
	if ticker != nil {
		ticker.Stop()
	}
	if done != nil {
		close(done)
	}
}

// sampleQuality takes in what the peer's feedback says about the link:
// the quality shown, broadcast when it changes; the loss the mic's encoder
// is told of; and, while sharing, the video quality sent, its capture
// restarted at a new one.
func (c *callSession) sampleQuality() {
	c.mu.Lock()
	pc, state := c.pc, c.state
	c.mu.Unlock()
	if pc == nil || state != callConnected {
		return
	}
	s := pc.LinkStats()
	c.linkLossPct.Store(int32(s.Loss * 100))

	c.mu.Lock()
	bucket, changed := linkQuality(s), false
	shown := bucket != c.quality
	c.quality = bucket
	sharing, useCamera := c.sharing && c.videoSource != nil, c.videoUseCamera
	adapter := c.videoAdapter()
	before := adapter.Current()
	adapter.SetCeiling(currentVideoQuality())
	if sharing {
		// Only while video goes out: without it, the link shows nothing
		// about what video would do to it.
		adapter.Update(s, time.Now())
	}
	after := adapter.Current()
	changed = after != before
	c.mu.Unlock()

	if changed && sharing {
		slog.Info("call: video quality follows the link", "sid", c.sid, "from", before, "to", after,
			"loss", s.Loss, "rtt", s.RTT, "congested", s.Congested, "estimate", s.Bitrate, "sent", s.Sent)
		c.switchVideoSource(pc, useCamera)
	}
	if shown {
		c.broadcastState(callConnected, "")
	}
}

// setVideoQuality sends video at q from now on, as far as the link
// allows: picked by hand, q is tried right away rather than stepped up to.
func (c *callSession) setVideoQuality(q call.VideoQuality) {
	c.mu.Lock()
	pc := c.pc
	before := c.videoAdapter().Current()
	c.adapter = call.NewQualityAdapter(q)
	restart := pc != nil && c.sharing && c.videoSource != nil && q != before
	useCamera := c.videoUseCamera
	c.mu.Unlock()
	if restart {
		slog.Info("call: video quality picked", "sid", c.sid, "from", before, "to", q)
		c.switchVideoSource(pc, useCamera)
	}
	c.broadcastUpdate()
}

// videoAdapter is the call's QualityAdapter, made on first use at the
// quality picked. c.mu must be held.
func (c *callSession) videoAdapter() *call.QualityAdapter {
	if c.adapter == nil {
		c.adapter = call.NewQualityAdapter(currentVideoQuality())
	}
	return c.adapter
}

// callSID generates a Jingle session ID: 128 random bits, hex-encoded, same
// shape as the stanza IDs xmpp.randomID produces.
func callSID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("kage-call-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}
