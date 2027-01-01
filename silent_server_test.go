package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jim-ww/kage/xmpp"
)

// silentSteps are the steps of connecting a server can go silent at.
var silentSteps = []string{
	"TLS handshake", "stream start", "authentication",
	"urn:ietf:params:xml:ns:xmpp-bind", "urn:xmpp:carbons:2", "jabber:iq:roster",
}

// hurryConnecting has a silent server given up on soon.
func hurryConnecting(t *testing.T) {
	t.Helper()
	dial, login, setup := xmpp.DialTimeout, xmpp.LoginTimeout, setupSilence
	t.Cleanup(func() { xmpp.DialTimeout, xmpp.LoginTimeout, setupSilence = dial, login, setup })
	xmpp.DialTimeout, xmpp.LoginTimeout, setupSilence = time.Second, time.Second, 500*time.Millisecond
}

// TestSilentServerRetried: a server that goes silent while we connect, at
// any step, is given up on and tried again, at start and after a drop.
func TestSilentServerRetried(t *testing.T) {
	for _, step := range silentSteps {
		t.Run("first connect/"+step, func(t *testing.T) {
			hurryConnecting(t)
			o := newOnlineAccount(t)
			o.srv.setSilentAt(step)
			o.start(t)
			o.awaitOnline(t)
			o.handlesEvents(t, "after")
			if !o.srv.wentSilent() {
				t.Error("the server never went silent")
			}
		})
	}
	// Past the login a reconnect is watched by the account's own keepalive.
	for _, step := range silentSteps[:5] {
		t.Run("reconnect/"+step, func(t *testing.T) {
			hurryConnecting(t)
			o := newOnlineAccount(t)
			o.start(t)
			o.awaitOnline(t)
			o.handlesEvents(t, "before")
			o.srv.setSilentAt(step)
			o.srv.drop()
			eventually(t, comeOnlineWait, "the server goes silent", o.srv.wentSilent)
			o.awaitOnline(t)
			o.handlesEvents(t, "after")
		})
	}
}

// TestOfflineWhileServerSilent: going offline ends an attempt to connect to
// a silent server at once, not when its time is up.
func TestOfflineWhileServerSilent(t *testing.T) {
	o := newOnlineAccount(t)
	o.srv.setSilentAt("stream start")
	done := make(chan struct{})
	go func() {
		defer close(done)
		connectAndSuperviseAccount(context.Background(), o.a.srv, o.a, 0, o.account, o.db, nil)
	}()
	eventually(t, comeOnlineWait, "the server goes silent", o.srv.wentSilent)
	s, err := o.a.session(0)
	if err != nil {
		t.Fatal(err)
	}
	s.goOffline(o.a)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("still connecting after going offline")
	}
}

// TestRegisterWithSilentServer: registering gives up too, saying why.
func TestRegisterWithSilentServer(t *testing.T) {
	for _, step := range silentSteps[:2] {
		t.Run(step, func(t *testing.T) {
			hurryConnecting(t)
			startFakeServer(t).setSilentAt(step)
			failed := make(chan error, 1)
			go func() { failed <- xmpp.Register(context.Background(), fakeUser, "pw", nil, nil, nil) }()
			select {
			case err := <-failed:
				if err == nil || !strings.Contains(err.Error(), "didn't answer in time") {
					t.Errorf("Register = %v, want that the server didn't answer", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("Register is still waiting")
			}
		})
	}
}
