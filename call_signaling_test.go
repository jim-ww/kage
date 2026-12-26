package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"

	"github.com/jim-ww/kage/call"
	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/xmpp"
)

func ended(c *callSession) bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

// TestJMIOnlyFromPeerOrOwnAccount checks a XEP-0353 element about the call
// is acted on only from whom it may come.
func TestJMIOnlyFromPeerOrOwnAccount(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name     string
		incoming bool
		state    callState
		ev       xmpp.JingleMessageEvent
		ends     bool
	}{
		{"retract from caller", true, callRingingLocal, xmpp.JingleMessageEvent{From: "bob@example.test/phone", Action: xmpp.JMIRetract}, true},
		{"retract from stranger", true, callRingingLocal, xmpp.JingleMessageEvent{From: "eve@example.test/x", Action: xmpp.JMIRetract}, false},
		{"retract from own device", true, callRingingLocal, xmpp.JingleMessageEvent{From: "alice@example.test/pc", Action: xmpp.JMIRetract}, false},
		{"reject from own device", true, callRingingLocal, xmpp.JingleMessageEvent{From: "alice@example.test/pc", Action: xmpp.JMIReject}, true},
		{"reject from caller", true, callRingingLocal, xmpp.JingleMessageEvent{From: "bob@example.test/phone", Action: xmpp.JMIReject}, false},
		{"accept from stranger", true, callRingingLocal, xmpp.JingleMessageEvent{From: "eve@example.test/x", Action: xmpp.JMIAccept}, false},
		{"accept from own device", true, callRingingLocal, xmpp.JingleMessageEvent{From: "Alice@example.test/pc", Action: xmpp.JMIAccept}, true},
		{"proceed carbon from own device", true, callRingingLocal, xmpp.JingleMessageEvent{From: "alice@example.test/pc", Action: xmpp.JMIProceed}, true},
		{"proceed carbon once answered here", true, callNegotiating, xmpp.JingleMessageEvent{From: "alice@example.test/pc", Action: xmpp.JMIProceed}, false},
		{"proceed from caller", true, callRingingLocal, xmpp.JingleMessageEvent{From: "bob@example.test/phone", Action: xmpp.JMIProceed}, false},
		{"reject from callee", false, callRingingRemote, xmpp.JingleMessageEvent{From: "bob@example.test/phone", Action: xmpp.JMIReject}, true},
		{"reject from stranger", false, callRingingRemote, xmpp.JingleMessageEvent{From: "eve@example.test/x", Action: xmpp.JMIReject}, false},
		{"reject from own device", false, callRingingRemote, xmpp.JingleMessageEvent{From: "alice@example.test/pc", Action: xmpp.JMIReject}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sess, c := newSetupTimeoutCall(t, tc.state)
			c.incoming = tc.incoming
			c.sid = "sid1"
			c.remoteJID = "bob@example.test/phone"
			tc.ev.SID = "sid1"
			sess.handleJingleMessage(ctx, nil, 0, tc.ev)
			if got := ended(c); got != tc.ends {
				t.Errorf("call ended = %v, want %v", got, tc.ends)
			}
		})
	}
}

// TestRingingOnlyFromCallee checks a <ringing/> from anyone but the callee
// doesn't move an outgoing call along.
func TestRingingOnlyFromCallee(t *testing.T) {
	ctx := context.Background()
	sess, c := newSetupTimeoutCall(t, callProposing)
	c.incoming, c.sid = false, "sid1"
	sess.handleJingleMessage(ctx, nil, 0, xmpp.JingleMessageEvent{From: "eve@example.test/x", SID: "sid1", Action: xmpp.JMIRinging})
	if s := c.currentState(); s != callProposing {
		t.Fatalf("state after a stranger's ringing = %s, want proposing", s)
	}
}

// TestJingleOnlyFromSessionPeer checks a Jingle IQ of the session is acted
// on only from the peer device the session is with.
func TestJingleOnlyFromSessionPeer(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		from string
		ends bool
	}{
		{"bob@example.test/phone", true},
		{"bob@example.test/laptop", false},
		{"eve@example.test/x", false},
	} {
		t.Run(tc.from, func(t *testing.T) {
			sess, c := newSetupTimeoutCall(t, callConnected)
			c.sid, c.remoteJID = "sid1", "bob@example.test/phone"
			sess.handleJingle(ctx, nil, 0, xmpp.JingleEvent{From: tc.from, Jingle: xmpp.JingleIQ{Action: xmpp.JingleActionSessionTerminate, SID: "sid1"}})
			if got := ended(c); got != tc.ends {
				t.Errorf("call ended = %v, want %v", got, tc.ends)
			}
		})
	}
}

func TestSeesOurPresence(t *testing.T) {
	sess := &accountSession{}
	if sess.seesOurPresence("bob@example.test") {
		t.Fatal("sees our presence with no roster")
	}
	sess.roster.Store(&map[string]rosterEntry{
		"from@example.test": {Subs: "from"},
		"both@example.test": {Subs: "both"},
		"to@example.test":   {Subs: "to"},
		"none@example.test": {Subs: "none"},
	})
	for jid, want := range map[string]bool{
		"from@example.test": true, "both@example.test": true,
		"to@example.test": false, "none@example.test": false, "eve@example.test": false,
	} {
		if got := sess.seesOurPresence(jid); got != want {
			t.Errorf("%s: %v, want %v", jid, got, want)
		}
	}
}

func TestCallOutcomeAnsweredElsewhere(t *testing.T) {
	if got := callOutcome("ended", reasonAnsweredElsewhere, false); got != "elsewhere" {
		t.Errorf("outcome = %q, want elsewhere", got)
	}
}

func TestJingleVerdict(t *testing.T) {
	const bob = "bob@example.test/phone"
	for _, tc := range []struct {
		name     string
		incoming bool
		state    callState
		from     string
		jingle   xmpp.JingleIQ
		want     xmpp.JingleVerdict
	}{
		// Bob isn't in this account's roster: see TestPlainInitiateFromStrangerRefused.
		{"new session-initiate", true, callNegotiating, bob, xmpp.JingleIQ{Action: xmpp.JingleActionSessionInitiate, SID: "other"}, xmpp.JingleServiceUnavailable},
		{"other sid", true, callConnected, bob, xmpp.JingleIQ{Action: xmpp.JingleActionTransportInfo, SID: "other"}, xmpp.JingleUnknownSession},
		{"other sender", true, callConnected, "eve@example.test/x", xmpp.JingleIQ{Action: xmpp.JingleActionTransportInfo, SID: "sid1"}, xmpp.JingleUnknownSession},
		{"transport-info", true, callConnected, bob, xmpp.JingleIQ{Action: xmpp.JingleActionTransportInfo, SID: "sid1"}, xmpp.JingleOK},
		{"initiate once answered", true, callNegotiating, bob, xmpp.JingleIQ{Action: xmpp.JingleActionSessionInitiate, SID: "sid1"}, xmpp.JingleOK},
		{"initiate before answer", true, callRingingLocal, bob, xmpp.JingleIQ{Action: xmpp.JingleActionSessionInitiate, SID: "sid1"}, xmpp.JingleOutOfOrder},
		{"initiate to caller", false, callNegotiating, bob, xmpp.JingleIQ{Action: xmpp.JingleActionSessionInitiate, SID: "sid1"}, xmpp.JingleOutOfOrder},
		{"accept to caller", false, callNegotiating, bob, xmpp.JingleIQ{Action: xmpp.JingleActionSessionAccept, SID: "sid1"}, xmpp.JingleOK},
		{"accept to callee", true, callNegotiating, bob, xmpp.JingleIQ{Action: xmpp.JingleActionSessionAccept, SID: "sid1"}, xmpp.JingleOutOfOrder},
		{"accept once connected", false, callConnected, bob, xmpp.JingleIQ{Action: xmpp.JingleActionSessionAccept, SID: "sid1"}, xmpp.JingleOutOfOrder},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sess, c := newSetupTimeoutCall(t, tc.state)
			c.incoming, c.sid, c.remoteJID = tc.incoming, "sid1", bob
			if got := sess.jingleVerdict(tc.from, tc.jingle); got != tc.want {
				t.Errorf("verdict = %v, want %v", got, tc.want)
			}
		})
	}
	t.Run("second initiate", func(t *testing.T) {
		sess, c := newSetupTimeoutCall(t, callNegotiating)
		c.incoming, c.sid, c.remoteJID, c.session = true, "sid1", bob, true
		if got := sess.jingleVerdict(bob, xmpp.JingleIQ{Action: xmpp.JingleActionSessionInitiate, SID: "sid1"}); got != xmpp.JingleOutOfOrder {
			t.Errorf("verdict = %v, want out of order", got)
		}
	})
	sess := &accountSession{}
	if got := sess.jingleVerdict("bob@example.test/phone", xmpp.JingleIQ{Action: xmpp.JingleActionTransportInfo, SID: "s"}); got != xmpp.JingleUnknownSession {
		t.Errorf("verdict with no call = %v, want unknown session", got)
	}
}

func TestJingleErrorEndsCall(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		ev   xmpp.JingleErrorEvent
		ends bool
	}{
		{xmpp.JingleErrorEvent{Action: xmpp.JingleActionSessionInitiate, Condition: "bad-request"}, true},
		{xmpp.JingleErrorEvent{Action: xmpp.JingleActionSessionAccept, Condition: "not-acceptable"}, true},
		{xmpp.JingleErrorEvent{Action: xmpp.JingleActionTransportInfo, Condition: "item-not-found", JingleCondition: "unknown-session"}, true},
		{xmpp.JingleErrorEvent{Action: xmpp.JingleActionTransportInfo, Condition: "bad-request"}, false},
		{xmpp.JingleErrorEvent{Action: xmpp.JingleActionSessionTerminate, Condition: "item-not-found"}, false},
	} {
		t.Run(tc.ev.Action+"/"+tc.ev.Condition, func(t *testing.T) {
			sess, c := newSetupTimeoutCall(t, callNegotiating)
			c.sid = "sid1"
			tc.ev.SID = "sid1"
			sess.handleJingleError(ctx, tc.ev)
			if got := ended(c); got != tc.ends {
				t.Errorf("call ended = %v, want %v", got, tc.ends)
			}
		})
	}
}

func TestTerminateReason(t *testing.T) {
	for _, tc := range []struct {
		r    *xmpp.JingleReason
		want string
	}{
		{nil, "terminated"},
		{&xmpp.JingleReason{Condition: xmpp.ReasonBusy}, "busy"},
		{&xmpp.JingleReason{Condition: xmpp.ReasonDecline}, "declined"},
		{&xmpp.JingleReason{Condition: xmpp.ReasonGone, Text: "left"}, "peer gone"},
		{&xmpp.JingleReason{Condition: "made-up", Text: "custom"}, "custom"},
		{&xmpp.JingleReason{Condition: "made-up"}, "terminated"},
	} {
		if got := terminateReason(tc.r); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.r, got, tc.want)
		}
	}
}

func TestFinishFromPeerEndsCall(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		from string
		ends bool
	}{
		{"bob@example.test/phone", true},
		{"alice@example.test/pc", false},
		{"eve@example.test/x", false},
	} {
		sess, c := newSetupTimeoutCall(t, callConnected)
		c.sid, c.remoteJID = "sid1", "bob@example.test/phone"
		sess.handleJingleMessage(ctx, nil, 0, xmpp.JingleMessageEvent{From: tc.from, SID: "sid1", Action: xmpp.JMIFinish, Reason: &xmpp.JingleReason{Condition: xmpp.ReasonSuccess}})
		if got := ended(c); got != tc.ends {
			t.Errorf("%s: call ended = %v, want %v", tc.from, got, tc.ends)
		}
	}
}

func TestBusyRejectLoggedBusy(t *testing.T) {
	sess, c := newSetupTimeoutCall(t, callRingingRemote)
	c.incoming, c.sid = false, "sid1"
	sess.handleJingleMessage(context.Background(), nil, 0, xmpp.JingleMessageEvent{From: "bob@example.test/phone", SID: "sid1", Action: xmpp.JMIReject, Reason: &xmpp.JingleReason{Condition: xmpp.ReasonBusy}})
	if !ended(c) {
		t.Fatal("call not ended")
	}
	if got := callOutcome("ended", reasonBusy, false); got != "busy" {
		t.Errorf("outcome = %q, want busy", got)
	}
}

// TestStaleProposeOnlyLogged checks a propose the server held back for
// longer than a call rings doesn't ring, and is logged as missed.
func TestStaleProposeOnlyLogged(t *testing.T) {
	_, db, err := storage.Open(filepath.Join(t.TempDir(), "calls.db"))
	if err != nil {
		t.Fatal(err)
	}
	sess := &accountSession{account: config.Account{JID: "alice@example.test"}, db: db}
	ctx := context.Background()
	sess.handleJingleMessage(ctx, nil, 0, xmpp.JingleMessageEvent{
		From: "bob@example.test/phone", SID: "old", Action: xmpp.JMIPropose, Media: "audio",
		Delayed: true, SentAt: time.Now().Add(-ringTimeout - time.Minute),
	})
	if sess.currentCall() != nil {
		t.Fatal("a stale propose rings")
	}
	rows, err := db.ListMessagesByRoster(ctx, storage.ListMessagesByRosterParams{AccountJid: "alice@example.test", RosterJid: nullString("bob@example.test"), StanzaType: ""})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Calloutcome.String != "missed" {
		t.Fatalf("call log = %+v, want one missed call", rows)
	}
}

func TestProposeWins(t *testing.T) {
	for _, tc := range []struct {
		ourSID, ourJID, theirSID, theirJID string
		want                               bool
	}{
		{"a1", "alice@x", "b2", "bob@x", true},
		{"b2", "alice@x", "a1", "bob@x", false},
		// By octets: uppercase sorts before lowercase.
		{"Z", "alice@x", "a", "bob@x", true},
		{"same", "alice@x", "same", "bob@x", true},
		{"same", "bob@x", "same", "alice@x", false},
	} {
		if got := proposeWins(tc.ourSID, tc.ourJID, tc.theirSID, tc.theirJID); got != tc.want {
			t.Errorf("%+v: %v, want %v", tc, got, tc.want)
		}
	}
}

func TestContentCreator(t *testing.T) {
	callee := &callSession{incoming: true}
	caller := &callSession{}
	if callee.role() != "responder" || caller.role() != "initiator" {
		t.Fatalf("roles: callee %s, caller %s", callee.role(), caller.role())
	}
	if got := callee.creator("0"); got != "initiator" {
		t.Errorf("session-initiate content creator = %s, want initiator", got)
	}
	callee.mu.Lock()
	callee.setCreatorLocked("2", callee.role())
	callee.mu.Unlock()
	if got := callee.creator("2"); got != "responder" {
		t.Errorf("callee's content-add creator = %s, want responder", got)
	}
}

func TestPlainInitiateFromStrangerRefused(t *testing.T) {
	sess := &accountSession{}
	sess.roster.Store(&map[string]rosterEntry{"bob@example.test": {Subs: "both"}})
	initiate := xmpp.JingleIQ{Action: xmpp.JingleActionSessionInitiate, SID: "s1"}
	if got := sess.jingleVerdict("eve@example.test/x", initiate); got != xmpp.JingleServiceUnavailable {
		t.Errorf("stranger's session-initiate: %v, want service unavailable", got)
	}
	if got := sess.jingleVerdict("bob@example.test/phone", initiate); got != xmpp.JingleOK {
		t.Errorf("contact's session-initiate: %v, want ok", got)
	}
}

func TestPlainCallAcceptWhileRinging(t *testing.T) {
	for _, plain := range []bool{true, false} {
		sess, c := newSetupTimeoutCall(t, callRingingRemote)
		c.incoming, c.plain, c.sid, c.remoteJID = false, plain, "sid1", "bob@example.test/phone"
		got := sess.jingleVerdict("bob@example.test/phone", xmpp.JingleIQ{Action: xmpp.JingleActionSessionAccept, SID: "sid1"})
		want := xmpp.JingleOutOfOrder
		if plain {
			want = xmpp.JingleOK
		}
		if got != want {
			t.Errorf("plain=%v: session-accept while ringing: %v, want %v", plain, got, want)
		}
	}
}

func TestPlainCallRingingInfo(t *testing.T) {
	sess, c := newSetupTimeoutCall(t, callProposing)
	c.incoming, c.plain, c.sid, c.remoteJID = false, true, "sid1", "bob@example.test/phone"
	sess.handleJingle(context.Background(), nil, 0, xmpp.JingleEvent{From: "bob@example.test/phone", Jingle: xmpp.JingleIQ{Action: xmpp.JingleActionSessionInfo, SID: "sid1", Ringing: &struct{}{}}})
	c.stopRing()
	if s := c.currentState(); s != callRingingRemote {
		t.Errorf("state = %s, want ringing-remote", s)
	}
}

func TestCallsWithJingle(t *testing.T) {
	all := []string{"urn:xmpp:jingle:1", "urn:xmpp:jingle:apps:rtp:audio", "urn:xmpp:jingle:transports:ice-udp:1", "urn:xmpp:jingle:apps:dtls:0"}
	if !callsWithJingle(all) {
		t.Error("full feature set refused")
	}
	if callsWithJingle(all[:3]) {
		t.Error("accepted without DTLS")
	}
}

func TestPeerMute(t *testing.T) {
	sess, c := newSetupTimeoutCall(t, callConnected)
	c.sid, c.remoteJID = "sid1", "bob@example.test/phone"
	c.remoteContents = []xmpp.JingleContent{
		{Name: "0", Description: &xmpp.RTPDescription{Media: "audio"}},
		{Name: "1", Description: &xmpp.RTPDescription{Media: "video"}},
	}
	info := func(mute, unmute *xmpp.RTPInfo) {
		sess.handleJingle(context.Background(), nil, 0, xmpp.JingleEvent{From: "bob@example.test/phone", Jingle: xmpp.JingleIQ{Action: xmpp.JingleActionSessionInfo, SID: "sid1", Mute: mute, Unmute: unmute}})
	}
	peerMuted := func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.peerMuted
	}
	info(&xmpp.RTPInfo{Name: "1"}, nil)
	if peerMuted() {
		t.Error("video mute taken as audio mute")
	}
	info(&xmpp.RTPInfo{Name: "0"}, nil)
	if !peerMuted() {
		t.Error("audio mute not taken")
	}
	info(nil, &xmpp.RTPInfo{Name: "0"})
	if peerMuted() {
		t.Error("audio unmute not taken")
	}
	info(&xmpp.RTPInfo{}, nil)
	if !peerMuted() {
		t.Error("mute of everything not taken")
	}
}

func TestUnsupportedSession(t *testing.T) {
	rtp := &xmpp.RTPDescription{Media: "audio"}
	ice := &xmpp.ICEUDPTransport{}
	for _, tc := range []struct {
		name     string
		contents []xmpp.JingleContent
		want     string
	}{
		{"rtp over ice", []xmpp.JingleContent{{Description: rtp, Transport: ice}}, ""},
		{"file transfer", []xmpp.JingleContent{{}}, xmpp.ReasonUnsupportedApps},
		{"rtp over another transport", []xmpp.JingleContent{{Description: rtp}}, xmpp.ReasonUnsupportedTransports},
		{"one content we take", []xmpp.JingleContent{{}, {Description: rtp, Transport: ice}}, ""},
	} {
		if got := unsupportedSession(xmpp.JingleIQ{Contents: tc.contents}); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestTerminateOnce(t *testing.T) {
	c := &callSession{remoteJID: "bob@example.test/phone"}
	if _, ok := c.claimTerminate(); ok {
		t.Error("terminating with no session")
	}
	c.session = true
	if to, ok := c.claimTerminate(); !ok || to != "bob@example.test/phone" {
		t.Errorf("first terminate: %q %v", to, ok)
	}
	if _, ok := c.claimTerminate(); ok {
		t.Error("terminated twice")
	}

	c = &callSession{remoteJID: "bob@example.test/phone", session: true}
	c.markTerminated()
	if _, ok := c.claimTerminate(); ok {
		t.Error("terminating a session the peer terminated")
	}
}

func TestPeerOfflineGrace(t *testing.T) {
	old := offlineGrace
	offlineGrace = 50 * time.Millisecond
	t.Cleanup(func() { offlineGrace = old })

	// Heard from within the grace: the call stays.
	sess, c := newSetupTimeoutCall(t, callConnected)
	c.remoteJID, c.session, c.terminated = "bob@example.test/phone", true, true
	sess.peerWentOffline(context.Background(), "bob@example.test/phone")
	time.Sleep(10 * time.Millisecond)
	c.heard()
	time.Sleep(100 * time.Millisecond)
	if c.currentState() == callEnded {
		t.Fatal("ended a call its peer was still heard on")
	}

	// Silent through it: ended.
	sess.peerWentOffline(context.Background(), "bob@example.test/phone")
	waitCallEnded(t, sess, c)

	// No session yet: ended at once.
	sess, c = newSetupTimeoutCall(t, callRingingLocal)
	c.remoteJID = "bob@example.test/phone"
	sess.peerWentOffline(context.Background(), "bob@example.test/phone")
	if c.currentState() != callEnded {
		t.Error("ringing call outlived its caller going offline")
	}
}

func TestContentRemoveOfEveryContentEnds(t *testing.T) {
	audio := xmpp.JingleContent{Creator: "initiator", Name: "0", Description: &xmpp.RTPDescription{Media: "audio"}}
	video := xmpp.JingleContent{Creator: "responder", Name: "1", Description: &xmpp.RTPDescription{Media: "video"}}
	sess, c := newSetupTimeoutCall(t, callConnected)
	c.remoteContents = []xmpp.JingleContent{audio, video}
	c.remoteGroup = bundleGroup([]string{"0", "1"})
	c.applyContentRemove(context.Background(), xmpp.JingleIQ{Contents: []xmpp.JingleContent{{Name: "1"}}})
	if c.currentState() == callEnded {
		t.Fatal("ended with audio left")
	}
	if names := c.remoteGroup.Contents; len(names) != 1 || names[0].Name != "0" {
		t.Errorf("group after removal %+v, want only 0", names)
	}
	c.applyContentRemove(context.Background(), xmpp.JingleIQ{Contents: []xmpp.JingleContent{{Name: "0"}}})
	waitCallEnded(t, sess, c)
}

func TestPeerHold(t *testing.T) {
	sess, c := newSetupTimeoutCall(t, callConnected)
	c.sid, c.remoteJID = "sid1", "bob@example.test/phone"
	info := func(j xmpp.JingleIQ) {
		j.Action, j.SID = xmpp.JingleActionSessionInfo, "sid1"
		sess.handleJingle(context.Background(), nil, 0, xmpp.JingleEvent{From: "bob@example.test/phone", Jingle: j})
	}
	held := func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.held
	}
	info(xmpp.JingleIQ{Hold: &struct{}{}})
	if !held() {
		t.Fatal("hold not taken")
	}
	info(xmpp.JingleIQ{Unhold: &struct{}{}})
	if held() {
		t.Error("unhold not taken")
	}
	info(xmpp.JingleIQ{Hold: &struct{}{}})
	info(xmpp.JingleIQ{Active: &struct{}{}})
	if held() {
		t.Error("active didn't end the hold")
	}
}

func TestRemoteRestartDetected(t *testing.T) {
	c := &callSession{remoteSet: true, pc: &call.PeerConnection{}}
	c.remoteContents = []xmpp.JingleContent{{Name: "0", Transport: &xmpp.ICEUDPTransport{Ufrag: "old"}}}
	info := func(ufrag string) xmpp.JingleIQ {
		return xmpp.JingleIQ{Contents: []xmpp.JingleContent{{Name: "0", Transport: &xmpp.ICEUDPTransport{Ufrag: ufrag, Candidates: []xmpp.ICECandidate{{}}}}}}
	}
	if c.remoteRestart(info("old")) {
		t.Error("same credentials taken as a restart")
	}
	if c.remoteRestart(info("")) {
		t.Error("no credentials taken as a restart")
	}
	if !c.remoteRestart(info("new")) {
		t.Error("new credentials not taken as a restart")
	}
}

func TestWithGathered(t *testing.T) {
	old := gatherWait
	gatherWait = 10 * time.Millisecond
	t.Cleanup(func() { gatherWait = old })
	pc, err := call.NewPeerConnection(nil, nil)
	if err != nil {
		t.Skip("no peer connection here:", err)
	}
	defer pc.Close()
	c := &callSession{pc: pc, done: make(chan struct{})}
	cand := xmpp.ICECandidate{Foundation: "1", Component: 1, Protocol: "udp", IP: "192.0.2.1", Port: 4000, Type: "host"}
	c.pendingLocal = []xmpp.ICECandidate{cand}
	given := &xmpp.ICEUDPTransport{Ufrag: "u", Pwd: "p"}
	contents := []xmpp.JingleContent{{Name: "0", Transport: given}, {Name: "1", Transport: &xmpp.ICEUDPTransport{}}}
	c.withGathered(pc, contents)
	if got := contents[0].Transport.Candidates; len(got) != 1 || got[0] != cand {
		t.Errorf("bundle-tag candidates %+v", got)
	}
	if len(given.Candidates) != 0 || len(contents[1].Transport.Candidates) != 0 {
		t.Error("candidates put elsewhere")
	}
	if len(c.pendingLocal) != 0 {
		t.Error("gathered candidates still queued to trickle")
	}
}

func TestContentAcceptOfAnotherContentIgnored(t *testing.T) {
	_, c := newSetupTimeoutCall(t, callConnected)
	c.pendingShare = true
	c.pendingShareContent = xmpp.JingleContent{Name: "2"}
	c.applyContentAccept(context.Background(), xmpp.JingleIQ{Contents: []xmpp.JingleContent{{Name: "3"}}})
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.pendingShare {
		t.Error("an answer for another content completed our content-add")
	}
}

func TestContentAddOfExistingContentRefused(t *testing.T) {
	sess, c := newSetupTimeoutCall(t, callConnected)
	c.sid, c.remoteJID = "sid1", "bob@example.test/phone"
	c.remoteContents = []xmpp.JingleContent{{Creator: "initiator", Name: "0"}}
	add := func(name string) xmpp.JingleVerdict {
		return sess.jingleVerdict("bob@example.test/phone", xmpp.JingleIQ{Action: xmpp.JingleActionContentAdd, SID: "sid1", Contents: []xmpp.JingleContent{{Creator: "responder", Name: name}}})
	}
	if got := add("0"); got != xmpp.JingleBadRequest {
		t.Errorf("content-add of content 0 again: %v, want bad request", got)
	}
	if got := add("1"); got != xmpp.JingleOK {
		t.Errorf("content-add of a new content: %v", got)
	}
}

// TestReplacingCallStaysMuted: a call answered in place of another, without
// asking the user, doesn't turn on the mic they muted.
func TestReplacingCallStaysMuted(t *testing.T) {
	for _, muted := range []bool{true, false} {
		_, old := newSetupTimeoutCall(t, callConnected)
		old.muted = muted
		_, c := newSetupTimeoutCall(t, callRingingLocal)
		c.inherit(old)
		if c.muted != muted {
			t.Errorf("muted = %v after a call muted = %v", c.muted, muted)
		}
	}
}

// TestEndedCallTakesNothing: what a call's setup brings once the call has
// ended is closed, and the call stays ended.
func TestEndedCallTakesNothing(t *testing.T) {
	_, c := newSetupTimeoutCall(t, callNegotiating)
	c.end(context.Background(), "ended", "hung up")
	pc, err := call.NewPeerConnection(nil, nil)
	if err != nil {
		t.Skip("no peer connection here:", err)
	}
	defer pc.Close()
	if err := c.takePeer(pc); !errors.Is(err, errCallEnded) {
		t.Errorf("takePeer = %v, want errCallEnded", err)
	}
	if _, err := pc.CreateOffer(); err == nil {
		t.Error("the peer connection is still open")
	}
	c.onConnectionState(context.Background(), webrtc.PeerConnectionStateConnected)
	if s := c.currentState(); s != callEnded || c.pc != nil || c.mediaStarted {
		t.Errorf("state %s, pc %v, media started %v after the call ended", s, c.pc, c.mediaStarted)
	}
}

type fakeVideoSource struct{ stopped chan struct{} }

func (f *fakeVideoSource) Run(func([]byte, time.Duration) error) error { <-f.stopped; return nil }
func (f *fakeVideoSource) Stop()                                       { close(f.stopped) }

// TestCaptureDoesntOutliveShare: a capture that has started by the time the
// call ended, or the share was stopped, is stopped.
func TestCaptureDoesntOutliveShare(t *testing.T) {
	pc, err := call.NewPeerConnection(nil, nil)
	if err != nil {
		t.Skip("no peer connection here:", err)
	}
	defer pc.Close()
	old := newVideoSource
	t.Cleanup(func() { newVideoSource = old })

	for _, tc := range []struct {
		name  string
		start func(c *callSession)
		stop  func(c *callSession)
	}{
		{"call ended", func(c *callSession) { c.beginScreenShareCapture(pc) }, func(c *callSession) { c.end(context.Background(), "ended", "") }},
		{"call ended on a switch", func(c *callSession) { c.sharing = true; c.switchVideoSource(pc, true) }, func(c *callSession) { c.end(context.Background(), "ended", "") }},
		{"share stopped on a switch", func(c *callSession) { c.sharing = true; c.switchVideoSource(pc, true) }, (*callSession).stopScreenShare},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, c := newSetupTimeoutCall(t, callConnected)
			src := &fakeVideoSource{stopped: make(chan struct{})}
			newVideoSource = func(bool, call.VideoQuality, call.VideoCodec) (call.VideoSource, error) {
				tc.stop(c)
				return src, nil
			}
			tc.start(c)
			select {
			case <-src.stopped:
			default:
				t.Error("still capturing")
			}
			if c.sharing || c.videoSource != nil {
				t.Error("still sharing")
			}
		})
	}
}

// TestAnswerWithUnofferedVideo: an audio call answered with video is
// refused, and starts no capture.
func TestAnswerWithUnofferedVideo(t *testing.T) {
	pc, err := call.NewPeerConnection(nil, nil)
	if err != nil {
		t.Skip("no peer connection here:", err)
	}
	defer pc.Close()
	old := newVideoSource
	t.Cleanup(func() { newVideoSource = old })
	newVideoSource = func(bool, call.VideoQuality, call.VideoCodec) (call.VideoSource, error) {
		t.Error("capture started")
		return nil, errors.New("no")
	}
	offer, err := pc.CreateOffer()
	if err != nil {
		t.Fatal(err)
	}
	contents, err := jingleContentsFromSDP(offer, true)
	if err != nil {
		t.Fatal(err)
	}
	video := contents[0]
	video.Name = "video"
	video.Description = &xmpp.RTPDescription{Media: "video", PayloadTypes: []xmpp.RTPPayloadType{{ID: 96, Name: "VP8", ClockRate: 90000}}}
	_, c := newSetupTimeoutCall(t, callNegotiating)
	c.incoming, c.pc = false, pc
	if err := c.applyAnswer(context.Background(), xmpp.JingleIQ{Contents: append(contents, video)}); err == nil {
		t.Error("answer taken")
	}
	if c.videoNegotiated {
		t.Error("video negotiated")
	}
}

// TestCandidatesWaitForNewCredentials: while restarting ICE, candidates
// aren't sent under the credentials being replaced.
func TestCandidatesWaitForNewCredentials(t *testing.T) {
	c := &callSession{ufrag: "old", signalingReady: true, remoteJID: "bob@example.test/phone"}
	c.pendingLocal = []xmpp.ICECandidate{{Foundation: "stale"}}
	c.holdLocalCandidates()
	c.sendCandidate(context.Background(), xmpp.ICECandidate{Foundation: "new"}) // no client: sending would panic
	if len(c.pendingLocal) != 1 || c.pendingLocal[0].Foundation != "new" {
		t.Errorf("waiting: %+v", c.pendingLocal)
	}
}

func TestRemoteCandidatesCapped(t *testing.T) {
	_, c := newSetupTimeoutCall(t, callNegotiating)
	info := xmpp.JingleIQ{Contents: []xmpp.JingleContent{{Name: "0", Transport: &xmpp.ICEUDPTransport{Candidates: make([]xmpp.ICECandidate, 100)}}}}
	c.addRemoteCandidates(context.Background(), info)
	c.addRemoteCandidates(context.Background(), info)
	if len(c.pendingRemote) != maxRemoteCandidates {
		t.Errorf("%d candidates kept, want %d", len(c.pendingRemote), maxRemoteCandidates)
	}
}

// TestBusyCallLoggedOnce: a propose that comes again while another call is
// on is one missed call.
func TestBusyCallLoggedOnce(t *testing.T) {
	sess, _ := newSetupTimeoutCall(t, callConnected)
	if !sess.firstWhileBusy("a") || sess.firstWhileBusy("a") || !sess.firstWhileBusy("b") {
		t.Error("the same call missed twice, or another not at all")
	}
}
