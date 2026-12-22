//go:build integration

package main

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/ipc"
	"github.com/jim-ww/kage/xmpp"
)

// TestChatStatesNotRepeated: a standalone chat state goes only when it's
// news - never twice in a row, nor <active/> after a message that said it
// (XEP-0085 §5.3).
func TestChatStatesNotRepeated(t *testing.T) {
	aliceAcc := newAccount(t)
	bobAcc := newAccount(t)
	prev := chatStatesEnabled.Load()
	t.Cleanup(func() { chatStatesEnabled.Store(prev) })
	chatStatesEnabled.Store(true)

	ctx := context.Background()
	tlsConfig := devtestTLSConfig(t)
	alice, err := xmpp.Dial(ctx, aliceAcc.jid, aliceAcc.pw, tlsConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer alice.Close()
	bob, err := xmpp.Dial(ctx, bobAcc.jid, bobAcc.pw, tlsConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer bob.Close()
	s := &accountSession{account: config.Account{JID: aliceAcc.jid}}
	s.client.Store(alice)
	s.noteChatStates(bobAcc.jid, true)

	for _, state := range []xmpp.ChatState{xmpp.ChatStateComposing, xmpp.ChatStateComposing, xmpp.ChatStateActive, xmpp.ChatStateActive, xmpp.ChatStateComposing} {
		if err := s.sendChatState(ctx, alice, bobAcc.jid, state); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.sendContent(ctx, alice, bobAcc.jid, "hi", xmpp.SendOptions{ChatStateActive: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.sendChatState(ctx, alice, bobAcc.jid, xmpp.ChatStateActive); err != nil {
		t.Fatal(err)
	}
	if err := s.sendChatState(ctx, alice, bobAcc.jid, xmpp.ChatStatePaused); err != nil {
		t.Fatal(err)
	}

	want := []xmpp.ChatState{xmpp.ChatStateComposing, xmpp.ChatStateActive, xmpp.ChatStateComposing, xmpp.ChatStateActive, xmpp.ChatStatePaused}
	var got []xmpp.ChatState
	deadline := time.After(5 * time.Second)
	for len(got) < len(want) {
		select {
		case ev := <-bob.Events():
			if cs, ok := ev.(xmpp.ChatStateEvent); ok && bareJID(cs.From) == aliceAcc.jid {
				got = append(got, cs.State)
			}
		case <-deadline:
			t.Fatalf("bob got %v, want %v", got, want)
		}
	}
	select {
	case ev := <-bob.Events():
		if cs, ok := ev.(xmpp.ChatStateEvent); ok {
			t.Fatalf("bob got another %v after %v", cs.State, got)
		}
	case <-time.After(500 * time.Millisecond):
	}
	if !slices.Equal(got, want) {
		t.Fatalf("bob got %v, want %v", got, want)
	}
}

// TestChatStatesAway: a chat no TUI shows is told we're inactive, then
// gone, and active once it's shown again (XEP-0085 §5.2).
func TestChatStatesAway(t *testing.T) {
	aliceAcc := newAccount(t)
	bobAcc := newAccount(t)
	prev, prevInactive, prevGone := chatStatesEnabled.Load(), chatInactiveAfter, chatGoneAfter
	t.Cleanup(func() { chatStatesEnabled.Store(prev); chatInactiveAfter, chatGoneAfter = prevInactive, prevGone })
	chatStatesEnabled.Store(true)
	chatInactiveAfter, chatGoneAfter = 200*time.Millisecond, 600*time.Millisecond

	ctx := context.Background()
	tlsConfig := devtestTLSConfig(t)
	alice, err := xmpp.Dial(ctx, aliceAcc.jid, aliceAcc.pw, tlsConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer alice.Close()
	bob, err := xmpp.Dial(ctx, bobAcc.jid, bobAcc.pw, tlsConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer bob.Close()
	s := &accountSession{account: config.Account{JID: aliceAcc.jid}}
	s.client.Store(alice)
	s.noteChatStates(bobAcc.jid, true)
	a := &adapter{sessions: []*accountSession{s}}
	const tui = ipc.ClientID(9001)
	t.Cleanup(func() { clientFocus.forget(tui) })

	states := func(n int) []xmpp.ChatState {
		t.Helper()
		var got []xmpp.ChatState
		deadline := time.After(5 * time.Second)
		for len(got) < n {
			select {
			case ev := <-bob.Events():
				if cs, ok := ev.(xmpp.ChatStateEvent); ok && bareJID(cs.From) == aliceAcc.jid {
					got = append(got, cs.State)
				}
			case <-deadline:
				t.Fatalf("bob got %v, want %d states", got, n)
			}
		}
		return got
	}
	a.SetFocusState(tui, aliceAcc.jid, bobAcc.jid, true)
	a.SetFocusState(tui, aliceAcc.jid, "", true)
	if got, want := states(2), []xmpp.ChatState{xmpp.ChatStateInactive, xmpp.ChatStateGone}; !slices.Equal(got, want) {
		t.Fatalf("away: bob got %v, want %v", got, want)
	}
	a.SetFocusState(tui, aliceAcc.jid, bobAcc.jid, true)
	if got := states(1); got[0] != xmpp.ChatStateActive {
		t.Fatalf("back: bob got %v, want active", got)
	}

	// Back before the timer: nothing at all.
	a.SetFocusState(tui, aliceAcc.jid, bobAcc.jid, false)
	a.SetFocusState(tui, aliceAcc.jid, bobAcc.jid, true)
	select {
	case ev := <-bob.Events():
		if cs, ok := ev.(xmpp.ChatStateEvent); ok {
			t.Fatalf("bob got %v for a moment away", cs.State)
		}
	case <-time.After(time.Second):
	}
}
