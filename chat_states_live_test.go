//go:build integration

package main

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/xmpp"
)

// TestChatStatesNotRepeated: a standalone chat state goes only when it's
// news - never twice in a row, nor <active/> after a message that said it
// (XEP-0085 §5.3).
func TestChatStatesNotRepeated(t *testing.T) {
	prev := chatStatesEnabled.Load()
	t.Cleanup(func() { chatStatesEnabled.Store(prev) })
	chatStatesEnabled.Store(true)

	ctx := context.Background()
	tlsConfig := devtestTLSConfig(t)
	alice, err := xmpp.Dial(ctx, "alice@localhost", "alicepw", tlsConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer alice.Close()
	bob, err := xmpp.Dial(ctx, "bob@localhost", "bobpw", tlsConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer bob.Close()
	s := &accountSession{account: config.Account{JID: "alice@localhost"}}
	s.client.Store(alice)
	s.noteChatStates("bob@localhost", true)

	for _, state := range []xmpp.ChatState{xmpp.ChatStateComposing, xmpp.ChatStateComposing, xmpp.ChatStateActive, xmpp.ChatStateActive, xmpp.ChatStateComposing} {
		if err := s.sendChatState(ctx, alice, "bob@localhost", state); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.sendContent(ctx, alice, "bob@localhost", "hi", xmpp.SendOptions{ChatStateActive: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.sendChatState(ctx, alice, "bob@localhost", xmpp.ChatStateActive); err != nil {
		t.Fatal(err)
	}
	if err := s.sendChatState(ctx, alice, "bob@localhost", xmpp.ChatStatePaused); err != nil {
		t.Fatal(err)
	}

	want := []xmpp.ChatState{xmpp.ChatStateComposing, xmpp.ChatStateActive, xmpp.ChatStateComposing, xmpp.ChatStateActive, xmpp.ChatStatePaused}
	var got []xmpp.ChatState
	deadline := time.After(5 * time.Second)
	for len(got) < len(want) {
		select {
		case ev := <-bob.Events():
			if cs, ok := ev.(xmpp.ChatStateEvent); ok && bareJID(cs.From) == "alice@localhost" {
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
