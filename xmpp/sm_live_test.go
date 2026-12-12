//go:build integration

package xmpp

import (
	"context"
	"encoding/xml"
	"testing"
	"time"

	"mellium.im/xmlstream"
	"mellium.im/xmpp/stanza"
)

// TestStreamMgmtAgainstProsody: a message alice sends is acknowledged by the
// server, and bob, who got it, has it counted as handled.
func TestStreamMgmtAgainstProsody(t *testing.T) {
	ctx := context.Background()
	alice, err := Dial(ctx, "alice@localhost", "alicepw", devtestTLSConfig(t))
	if err != nil {
		t.Fatalf("dial alice: %v", err)
	}
	defer alice.Close()
	bob, err := Dial(ctx, "bob@localhost", "bobpw", devtestTLSConfig(t))
	if err != nil {
		t.Fatalf("dial bob: %v", err)
	}
	defer bob.Close()

	id, err := alice.Send(ctx, "bob@localhost", "acknowledge this", SendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitForMessage(t, bob, id, 10*time.Second)

	deadline := time.Now().Add(10 * time.Second)
	for {
		alice.sm.mu.Lock()
		on, acked, unacked := alice.sm.outOn && alice.sm.inOn, alice.sm.acked, len(alice.sm.unacked)
		alice.sm.mu.Unlock()
		if on && acked > 0 && unacked == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("alice: counting %v, %d acknowledged, %d not", on, acked, unacked)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if h, ok := bob.sm.receivedCount(); !ok || h == 0 {
		t.Errorf("bob: receivedCount() = %d, %v", h, ok)
	}
}

// TestStreamResumptionAgainstProsody: after alice's connection drops, her
// stream is resumed on the same address, and a message sent to her while it
// was down arrives on it.
func TestStreamResumptionAgainstProsody(t *testing.T) {
	ctx := context.Background()
	alice, err := Dial(ctx, "alice@localhost", "alicepw", devtestTLSConfig(t))
	if err != nil {
		t.Fatalf("dial alice: %v", err)
	}
	bob, err := Dial(ctx, "bob@localhost", "bobpw", devtestTLSConfig(t))
	if err != nil {
		t.Fatalf("dial bob: %v", err)
	}
	defer bob.Close()

	deadline := time.Now().Add(5 * time.Second)
	for !alice.Resumable() {
		if time.Now().After(deadline) {
			t.Fatal("alice's stream isn't resumable")
		}
		time.Sleep(20 * time.Millisecond)
	}
	address := alice.session.LocalAddr()
	alice.Kill()
	for range alice.Events() {
	}

	// Not Send: it would ask alice's address what it supports first, and
	// wait for her answer.
	const id = "while-away"
	body := xmlstream.Wrap(xmlstream.Token(xml.CharData("while you were away")), xml.StartElement{Name: xml.Name{Local: "body"}})
	if err := bob.session.Send(ctx, stanza.Message{ID: id, To: address, Type: stanza.ChatMessage}.Wrap(body)); err != nil {
		t.Fatal(err)
	}

	resumed, err := Reconnect(ctx, alice, "alicepw", devtestTLSConfig(t))
	if err != nil {
		t.Fatalf("reconnecting alice: %v", err)
	}
	defer resumed.Close()
	if !resumed.Resumed() {
		t.Fatal("alice's stream wasn't resumed")
	}
	if got := resumed.session.LocalAddr(); !got.Equal(address) {
		t.Errorf("resumed as %s, want %s", got, address)
	}
	waitForMessage(t, resumed, id, 10*time.Second)
}
