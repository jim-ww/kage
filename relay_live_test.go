//go:build integration

package main

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/socks"
	"github.com/jim-ww/kage/socks/sockstest"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
)

// needTURN skips the test unless devtest/turn is up.
func needTURN(t *testing.T) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", "127.0.0.1:3478", time.Second)
	if err != nil {
		t.Skip("devtest/turn isn't running:", err)
	}
	conn.Close()
}

// onlyRelayed checks a peer was told of relays alone, of one at least.
func onlyRelayed(t *testing.T, cands []xmpp.ICECandidate) {
	t.Helper()
	if len(cands) == 0 {
		t.Error("no candidates")
	}
	for _, c := range cands {
		if c.Type != "relay" || c.RelAddr != "" {
			t.Errorf("the peer was told of %+v", c)
		}
	}
}

// TestRelayedCall: a call to someone who isn't a contact connects, telling
// them of the relay only; they, whose contact calls, connect as ever.
func TestRelayedCall(t *testing.T) {
	needTURN(t)
	skipIfNoCallNetwork(t)
	useNullCallAudio(t)
	useRelay(t, config.RelayStrangers)
	aliceAcc, bobAcc := newAccount(t), newAccount(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	alice := newCallTestSession(t, ctx, aliceAcc.jid, aliceAcc.pw)
	bob := newCallTestSession(t, ctx, bobAcc.jid, bobAcc.pw)
	storeCallIdentities(t, alice, bob)
	go listen(ctx, nil, 0, alice)
	go listen(ctx, nil, 0, bob)
	bob.roster.Store(&map[string]rosterEntry{aliceAcc.jid: {Subs: "both"}})

	if err := alice.startCall(ctx, nil, 0, bobAcc.jid); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = alice.hangupCall(ctx) })
	waitCallState(t, bob, callRingingLocal, 5*time.Second)
	if err := bob.answerCall(ctx); err != nil {
		t.Fatal(err)
	}
	waitCallPCState(t, alice, webrtc.PeerConnectionStateConnected, 15*time.Second)
	waitCallPCState(t, bob, webrtc.PeerConnectionStateConnected, 15*time.Second)

	c := bob.currentCall()
	c.mu.Lock()
	defer c.mu.Unlock()
	var cands []xmpp.ICECandidate
	for _, content := range c.remoteContents {
		if content.Transport != nil {
			cands = append(cands, content.Transport.Candidates...)
		}
	}
	onlyRelayed(t, cands)
}

// TestRelayedFile: a file sent directly to someone who isn't a contact goes
// over the relay, telling them of that only.
func TestRelayedFile(t *testing.T) {
	needTURN(t)
	useRelay(t, config.RelayAll)
	ctx, alice, bob, path, _ := directSendTest(t)
	if _, err := alice.sendFileDirect(ctx, nil, 0, alice.client.Load(), bob.account.JID, path, true); err != nil {
		t.Fatal(err)
	}
	sent := onlyTransfer(t, alice)
	got := waitTransfer(t, bob, sent.sid)
	if got.offer.Transport == nil {
		t.Fatal("offered in-band, not over the relay")
	}
	onlyRelayed(t, got.offer.Transport.Candidates)
	if err := got.accept(); err != nil {
		t.Fatal(err)
	}
	eventually(t, 15*time.Second, "sending the file", func() bool {
		sent.mu.Lock()
		defer sent.mu.Unlock()
		return sent.state == "sent"
	})
	sent.mu.Lock()
	defer sent.mu.Unlock()
	if sent.route != ui.RouteRelayed {
		t.Errorf("the file went %q, want relayed", sent.route)
	}
}

// TestNoRelayNoCall: with no TURN server, a call that needs one isn't made,
// and doesn't ring the peer; one that comes keeps ringing, unanswered.
func TestNoRelayNoCall(t *testing.T) {
	useNullCallAudio(t)
	useRelay(t, config.RelayAll)
	was := listICEServices
	listICEServices = func(context.Context, *xmpp.Client) ([]xmpp.ExternalService, error) { return nil, nil }
	t.Cleanup(func() { listICEServices = was })
	aliceAcc, bobAcc := newAccount(t), newAccount(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	alice := newCallTestSession(t, ctx, aliceAcc.jid, aliceAcc.pw)
	bob := newCallTestSession(t, ctx, bobAcc.jid, bobAcc.pw)
	go listen(ctx, nil, 0, alice)
	go listen(ctx, nil, 0, bob)

	if err := alice.startCall(ctx, nil, 0, bobAcc.jid); !errors.Is(err, errNoRelay) {
		t.Fatalf("calling: %v, want %v", err, errNoRelay)
	}
	if alice.currentCall() != nil {
		t.Error("the call goes on")
	}
	time.Sleep(500 * time.Millisecond)
	if bob.currentCall() != nil {
		t.Fatal("it rang")
	}

	callRelay.Store(config.RelayOff)
	if err := alice.startCall(ctx, nil, 0, bobAcc.jid); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = alice.hangupCall(ctx) })
	waitCallState(t, bob, callRingingLocal, 5*time.Second)
	callRelay.Store(config.RelayAll)
	if err := bob.answerCall(ctx); !errors.Is(err, errNoRelay) {
		t.Fatalf("answering: %v, want %v", err, errNoRelay)
	}
	if got := bob.currentCall().currentState(); got != callRingingLocal {
		t.Errorf("state %s, want it still ringing", got)
	}
}

// TestRelayedFileThroughProxy: an account behind a proxy reaches the relay
// through it, and sends its file over that.
func TestRelayedFileThroughProxy(t *testing.T) {
	needTURN(t)
	was := listICEServices
	t.Cleanup(func() { listICEServices = was })
	listICEServices = func(ctx context.Context, client *xmpp.Client) ([]xmpp.ExternalService, error) {
		svcs, err := client.ICEServices(ctx)
		for i := range svcs {
			svcs[i].Transport = "tcp" // coturn takes both, Prosody tells of UDP
		}
		return svcs, err
	}
	ctx, alice, bob, path, _ := directSendTest(t)
	srv := sockstest.Start(t, func(addr string) string { return addr })
	via, err := socks.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	r := &route{via: via}
	r.ctx, r.stop = context.WithCancel(ctx)
	defer r.stop()
	alice.route.Store(r) // its stream stays as it is
	if _, err := alice.sendFileDirect(ctx, nil, 0, alice.client.Load(), bob.account.JID, path, true); err != nil {
		t.Fatal(err)
	}
	sent := onlyTransfer(t, alice)
	got := waitTransfer(t, bob, sent.sid)
	if got.offer.Transport == nil {
		t.Fatal("offered in-band, not over the relay")
	}
	onlyRelayed(t, got.offer.Transport.Candidates)
	if err := got.accept(); err != nil {
		t.Fatal(err)
	}
	eventually(t, 15*time.Second, "sending the file", func() bool {
		sent.mu.Lock()
		defer sent.mu.Unlock()
		return sent.state == "sent" && sent.route == ui.RouteRelayed
	})
	if len(srv.Asked()) == 0 {
		t.Error("the relay was reached around the proxy")
	}
}
