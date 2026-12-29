//go:build integration

package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jim-ww/kage/call"
	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/xmpp"
	omemolib "github.com/jim-ww/omemo-go"
	"github.com/pion/webrtc/v4"
)

// skipIfNoCallNetwork skips the test when ICE gathering fails because the
// sandbox has no usable network stack to enumerate - see
// call/loopback_test.go's skipIfNoNetwork, same root cause (some sandboxes
// block AF_NETLINK entirely: "route ip+net: netlinkrib: operation not
// supported"), just probed here without a live PeerConnection since this
// package's callSession, not call.PeerConnection, is what's under test.
func skipIfNoCallNetwork(t *testing.T) {
	t.Helper()
	pc, err := call.NewPeerConnection(nil, nil)
	if err != nil {
		if strings.Contains(err.Error(), "netlinkrib") {
			t.Skipf("no usable network stack in this sandbox for a live call test: %v", err)
		}
		t.Fatalf("probing for a usable network stack: %v", err)
	}
	defer pc.Close()
	if _, err := pc.CreateOffer(); err != nil && strings.Contains(err.Error(), "netlinkrib") {
		t.Skipf("no usable network stack in this sandbox for a live call test: %v", err)
	}
}

// useNullCallAudio gives the test's calls audio devices that need no sound
// card: a speaker that fails to open ends the call, which where there's
// none it would right after connecting - or before, racing the test.
func useNullCallAudio(t *testing.T) {
	t.Helper()
	t.Cleanup(call.UseNullAudio())
}

// newCallTestSession dials a devtest prosody account and wires a bare
// accountSession around it - just enough state for the call/Jingle path
// (callsession.go), same shape as mam_live_race_test.go's sessions. A real
// on-disk db (rather than nil) matters here specifically because
// callSession.end -> logCall -> storage.Queries.InsertCallLog panics on a
// nil *Queries (a sql.DB method call on a nil receiver), unlike
// checkAndPinCallFingerprint elsewhere which tolerates db == nil.
func newCallTestSession(t *testing.T, ctx context.Context, jid, pw string) *accountSession {
	t.Helper()
	tlsConfig := devtestTLSConfig(t)
	client, err := xmpp.Dial(ctx, jid, pw, tlsConfig)
	if err != nil {
		t.Fatalf("dial %s: %v", jid, err)
	}
	t.Cleanup(func() { client.Close() })
	_, db, err := storage.Open(filepath.Join(t.TempDir(), "call-e2e.db"))
	if err != nil {
		t.Fatalf("open storage for %s: %v", jid, err)
	}
	sess := &accountSession{account: config.Account{JID: jid, Password: pw}, db: db}
	sess.client.Store(client)
	return sess
}

// storeCallIdentities gives sessions the OMEMO identity their call
// certificates are derived from.
func storeCallIdentities(t *testing.T, sessions ...*accountSession) {
	t.Helper()
	for _, s := range sessions {
		if err := s.omemoStore(omemolib.ProtocolV1).SetIdentityKeyPair(t.Context(), []byte(s.account.JID)); err != nil {
			t.Fatalf("storing an identity for %s: %v", s.account.JID, err)
		}
	}
}

// waitCallPCState polls s's current call's peer connection until it reaches
// want or the deadline passes, returning the last-seen state (or "no call"/
// "no peer connection" if the session never got that far) on timeout.
func waitCallPCState(t *testing.T, s *accountSession, want webrtc.PeerConnectionState, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last string
	for time.Now().Before(deadline) {
		c := s.currentCall()
		if c == nil {
			last = "no call"
		} else {
			c.mu.Lock()
			pc := c.pc
			state := c.state
			c.mu.Unlock()
			if pc == nil {
				last = "no peer connection (call state=" + state.String() + ")"
			} else {
				got := pc.ConnectionState()
				last = "pc state=" + got.String() + " (call state=" + state.String() + ")"
				if got == want {
					return
				}
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s: peer connection never reached %s within %s - last seen: %s", s.account.JID, want, timeout, last)
}

// waitCallState polls s's current call's lifecycle state until it reaches
// want or the deadline passes.
func waitCallState(t *testing.T, s *accountSession, want callState, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last callState = callIdle
	for time.Now().Before(deadline) {
		c := s.currentCall()
		if c != nil {
			last = c.currentState()
			if last == want {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s: call never reached state %s within %s - last seen: %s", s.account.JID, want, timeout, last)
}

// TestCallVideoFromStartReachesConnected reproduces a real "accepted call,
// stuck connecting forever" incident captured live in debug.log
// (2026-08-12T14:54-14:55, sid=ffde1c1ead0c0aeacb9913fa0fee7fe7): an
// outgoing video call (startVideoCall, autoStartVideo bundled into the very
// first offer - see initiateSession) went proposing -> ringing-remote ->
// negotiating, its ICE peer connection logged "connecting", and then just
// sat there - no candidate errors, no ICE failure, nothing - until the peer
// gave up and sent a session-terminate 18 seconds later. Plain audio-only
// calls in the same logs reliably reach "connected" within a second or two,
// so this isolates whether bundling video into the initial offer specifically
// is what breaks ICE for a real two-account Jingle exchange (as opposed to
// pion in isolation - call/loopback_test.go's TestLoopbackVideoFromStart
// already proves pion itself handles a video-from-start offer/answer fine).
func TestCallVideoFromStartReachesConnected(t *testing.T) {
	aliceAcc := newAccount(t)
	bobAcc := newAccount(t)
	skipIfNoCallNetwork(t)
	useNullCallAudio(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	alice := newCallTestSession(t, ctx, aliceAcc.jid, aliceAcc.pw)
	bob := newCallTestSession(t, ctx, bobAcc.jid, bobAcc.pw)
	storeCallIdentities(t, alice, bob)

	go listen(ctx, nil, 0, alice)
	go listen(ctx, nil, 0, bob)

	if _, err := alice.doStartCall(ctx, nil, 0, bobAcc.jid, true /* autoVideo */, false /* useCamera */); err != nil {
		t.Fatalf("alice: starting video call: %v", err)
	}
	t.Cleanup(func() {
		if c := alice.currentCall(); c != nil {
			_ = alice.hangupCall(ctx)
		}
		if c := bob.currentCall(); c != nil {
			_ = bob.hangupCall(ctx)
		}
	})

	waitCallState(t, bob, callRingingLocal, 5*time.Second)
	if err := bob.answerCall(ctx); err != nil {
		t.Fatalf("bob: answering call: %v", err)
	}

	waitCallPCState(t, alice, webrtc.PeerConnectionStateConnected, 15*time.Second)
	waitCallPCState(t, bob, webrtc.PeerConnectionStateConnected, 15*time.Second)
}

// TestCallAudioOnlyReachesConnected is the control for
// TestCallVideoFromStartReachesConnected: a plain audio call between the
// same two accounts, which the historical logs show reliably connecting.
func TestCallAudioOnlyReachesConnected(t *testing.T) {
	aliceAcc := newAccount(t)
	bobAcc := newAccount(t)
	skipIfNoCallNetwork(t)
	useNullCallAudio(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	alice := newCallTestSession(t, ctx, aliceAcc.jid, aliceAcc.pw)
	bob := newCallTestSession(t, ctx, bobAcc.jid, bobAcc.pw)
	storeCallIdentities(t, alice, bob)

	go listen(ctx, nil, 0, alice)
	go listen(ctx, nil, 0, bob)

	if err := alice.startCall(ctx, nil, 0, bobAcc.jid); err != nil {
		t.Fatalf("alice: starting call: %v", err)
	}
	t.Cleanup(func() {
		if c := alice.currentCall(); c != nil {
			_ = alice.hangupCall(ctx)
		}
		if c := bob.currentCall(); c != nil {
			_ = bob.hangupCall(ctx)
		}
	})

	waitCallState(t, bob, callRingingLocal, 5*time.Second)
	if err := bob.answerCall(ctx); err != nil {
		t.Fatalf("bob: answering call: %v", err)
	}

	waitCallPCState(t, alice, webrtc.PeerConnectionStateConnected, 15*time.Second)
	waitCallPCState(t, bob, webrtc.PeerConnectionStateConnected, 15*time.Second)
}

// TestCallTieBreakConnectsOneCall checks two accounts calling each other at
// once end up in one call (XEP-0353 §4.1): the lower session ID's.
func TestCallTieBreakConnectsOneCall(t *testing.T) {
	aliceAcc := newAccount(t)
	bobAcc := newAccount(t)
	skipIfNoCallNetwork(t)
	useNullCallAudio(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	alice := newCallTestSession(t, ctx, aliceAcc.jid, aliceAcc.pw)
	bob := newCallTestSession(t, ctx, bobAcc.jid, bobAcc.pw)
	storeCallIdentities(t, alice, bob)

	go listen(ctx, nil, 0, alice)
	go listen(ctx, nil, 0, bob)

	aliceCall, err := alice.doStartCall(ctx, nil, 0, bobAcc.jid, false, false)
	if err != nil {
		t.Fatalf("alice: starting call: %v", err)
	}
	bobCall, err := bob.doStartCall(ctx, nil, 0, aliceAcc.jid, false, false)
	if err != nil {
		t.Fatalf("bob: starting call: %v", err)
	}
	t.Cleanup(func() {
		if c := alice.currentCall(); c != nil {
			_ = alice.hangupCall(ctx)
		}
		if c := bob.currentCall(); c != nil {
			_ = bob.hangupCall(ctx)
		}
	})
	want := aliceCall.sid
	if bobCall.sid < want {
		want = bobCall.sid
	}

	waitCallPCState(t, alice, webrtc.PeerConnectionStateConnected, 15*time.Second)
	waitCallPCState(t, bob, webrtc.PeerConnectionStateConnected, 15*time.Second)
	for name, s := range map[string]*accountSession{"alice": alice, "bob": bob} {
		if c := s.currentCall(); c == nil || c.sid != want {
			t.Errorf("%s: call %v, want the lower sid %s", name, c, want)
		}
	}
}

// TestCallPlainJingleConnects checks a call started with a session-initiate
// alone, as from a client without XEP-0353, rings and connects.
func TestCallPlainJingleConnects(t *testing.T) {
	aliceAcc := newAccount(t)
	bobAcc := newAccount(t)
	skipIfNoCallNetwork(t)
	useNullCallAudio(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	alice := newCallTestSession(t, ctx, aliceAcc.jid, aliceAcc.pw)
	bob := newCallTestSession(t, ctx, bobAcc.jid, bobAcc.pw)
	storeCallIdentities(t, alice, bob)
	// Bob takes calls without a propose only from who sees his presence.
	bob.roster.Store(&map[string]rosterEntry{aliceAcc.jid: {Subs: "both"}})

	go listen(ctx, nil, 0, alice)
	go listen(ctx, nil, 0, bob)

	c := &callSession{
		sess: alice, client: alice.client.Load(), peer: bobAcc.jid,
		remoteJID: bob.client.Load().FullJID(), sid: callSID(), state: callProposing,
		contentName: jingleContentName, done: make(chan struct{}), plain: true,
	}
	alice.callMu.Lock()
	alice.call = c
	alice.callMu.Unlock()
	t.Cleanup(func() {
		if c := alice.currentCall(); c != nil {
			_ = alice.hangupCall(ctx)
		}
		if c := bob.currentCall(); c != nil {
			_ = bob.hangupCall(ctx)
		}
	})
	if err := c.initiateSession(ctx); err != nil {
		t.Fatalf("alice: session-initiate: %v", err)
	}

	waitCallState(t, bob, callRingingLocal, 5*time.Second)
	waitCallState(t, alice, callRingingRemote, 5*time.Second)
	if err := bob.answerCall(ctx); err != nil {
		t.Fatalf("bob: answering call: %v", err)
	}
	waitCallPCState(t, alice, webrtc.PeerConnectionStateConnected, 15*time.Second)
	waitCallPCState(t, bob, webrtc.PeerConnectionStateConnected, 15*time.Second)
}

// TestCallPlainTieBreakConnectsOneCall is TestCallTieBreakConnectsOneCall
// with Jingle alone (XEP-0166 §7.2.16).
func TestCallPlainTieBreakConnectsOneCall(t *testing.T) {
	accs := []testAccount{newAccount(t), newAccount(t)}
	skipIfNoCallNetwork(t)
	useNullCallAudio(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var sessions []*accountSession
	for _, acc := range accs {
		sessions = append(sessions, newCallTestSession(t, ctx, acc.jid, acc.pw))
	}
	storeCallIdentities(t, sessions...)
	var calls []*callSession
	for i, s := range sessions {
		peer := 1 - i
		s.roster.Store(&map[string]rosterEntry{accs[peer].jid: {Subs: "both"}})
		c := &callSession{
			sess: s, client: s.client.Load(), peer: accs[peer].jid,
			remoteJID: sessions[peer].client.Load().FullJID(), sid: callSID(), state: callProposing,
			contentName: jingleContentName, done: make(chan struct{}), plain: true,
		}
		s.call = c
		calls = append(calls, c)
		t.Cleanup(func() {
			if s.currentCall() != nil {
				_ = s.hangupCall(ctx)
			}
		})
	}
	// Neither hears of the other's before both are sent.
	for _, c := range calls {
		if err := c.initiateSession(ctx); err != nil {
			t.Fatalf("session-initiate: %v", err)
		}
	}
	for _, s := range sessions {
		go listen(ctx, nil, 0, s)
	}

	want := min(calls[0].sid, calls[1].sid)
	for i, s := range sessions {
		waitCallPCState(t, s, webrtc.PeerConnectionStateConnected, 15*time.Second)
		if c := s.currentCall(); c == nil || c.sid != want {
			t.Errorf("caller %d: call %v, want the lower sid %s", i, c, want)
		}
	}
}

// TestCallRestartsOverANewConnection: a call whose initiator lost its
// server along with its media restarts ICE over the connection that
// replaced it.
func TestCallRestartsOverANewConnection(t *testing.T) {
	aliceAcc, bobAcc := newAccount(t), newAccount(t)
	skipIfNoCallNetwork(t)
	useNullCallAudio(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	alice := newCallTestSession(t, ctx, aliceAcc.jid, aliceAcc.pw)
	bob := newCallTestSession(t, ctx, bobAcc.jid, bobAcc.pw)
	storeCallIdentities(t, alice, bob)
	go listen(ctx, nil, 0, alice)
	go listen(ctx, nil, 0, bob)

	c, err := alice.doStartCall(ctx, nil, 0, bobAcc.jid, false, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, s := range []*accountSession{alice, bob} {
			if s.currentCall() != nil {
				_ = s.hangupCall(ctx)
			}
		}
	})
	waitCallState(t, bob, callRingingLocal, 5*time.Second)
	if err := bob.answerCall(ctx); err != nil {
		t.Fatal(err)
	}
	waitCallState(t, alice, callConnected, 15*time.Second)
	waitCallState(t, bob, callConnected, 15*time.Second)
	creds := func() (ours, theirs string) {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.ufrag, c.remoteContents[0].Transport.Ufrag
	}
	ours, theirs := creds()

	dead := alice.client.Load()
	dead.Kill()
	<-dead.Done()
	c.attemptICERestart(ctx) // waits for the connection
	a := &adapter{sessions: []*accountSession{alice}}
	alice.tlsConfig = devtestTLSConfig(t)
	reconnectWithBackoff(ctx, ctx, a, alice, dead)
	t.Cleanup(func() { alice.client.Load().Close() })
	go listen(ctx, nil, 0, alice)

	deadline := time.Now().Add(20 * time.Second)
	for {
		nowOurs, nowTheirs := creds()
		if nowOurs != ours && nowTheirs != theirs && c.pc.ConnectionState() == webrtc.PeerConnectionStateConnected {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("not restarted: ours %s, was %s; theirs %s, was %s; %s", nowOurs, ours, nowTheirs, theirs, c.pc.ConnectionState())
		}
		time.Sleep(50 * time.Millisecond)
	}
}
