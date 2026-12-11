package main

import (
	"context"
	"testing"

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
