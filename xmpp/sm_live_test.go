//go:build integration

package xmpp

import (
	"context"
	"encoding/xml"
	"slices"
	"testing"
	"time"

	"mellium.im/xmlstream"
	"mellium.im/xmpp/stanza"
)

// TestStreamMgmtAgainstProsody: a message alice sends is acknowledged by the
// server, and bob, who got it, has it counted as handled.
func TestStreamMgmtAgainstProsody(t *testing.T) {
	aliceAcc := newAccount(t)
	bobAcc := newAccount(t)
	ctx := context.Background()
	alice, err := Dial(ctx, aliceAcc.jid, aliceAcc.pw, devtestTLSConfig(t))
	if err != nil {
		t.Fatalf("dial alice: %v", err)
	}
	defer alice.Close()
	bob, err := Dial(ctx, bobAcc.jid, bobAcc.pw, devtestTLSConfig(t))
	if err != nil {
		t.Fatalf("dial bob: %v", err)
	}
	defer bob.Close()

	id, err := alice.Send(ctx, bobAcc.jid, "acknowledge this", SendOptions{})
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
	aliceAcc := newAccount(t)
	bobAcc := newAccount(t)
	ctx := context.Background()
	alice, err := Dial(ctx, aliceAcc.jid, aliceAcc.pw, devtestTLSConfig(t))
	if err != nil {
		t.Fatalf("dial alice: %v", err)
	}
	bob, err := Dial(ctx, bobAcc.jid, bobAcc.pw, devtestTLSConfig(t))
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

	resumed, err := Reconnect(ctx, alice, aliceAcc.pw, devtestTLSConfig(t), nil)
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

// TestUnackedResentAfterFailedResume: a message the broken stream's server
// never acknowledged is kept when the server won't resume that stream, and
// reaches its recipient when resent on the new one.
func TestUnackedResentAfterFailedResume(t *testing.T) {
	aliceAcc := newAccount(t)
	bobAcc := newAccount(t)
	alice, bob := dialAliceBob(t, aliceAcc, bobAcc)
	ctx := context.Background()
	deadline := time.Now().Add(5 * time.Second)
	for !alice.Resumable() {
		if time.Now().After(deadline) {
			t.Fatal("alice's stream isn't resumable")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Written, never handled: lost with the stream, which the server
	// doesn't know to resume.
	alice.sm.mu.Lock()
	alice.sm.unacked = append(alice.sm.unacked, []byte(`<message to='`+bobAcc.jid+`' id='lost-1' type='chat'><body>still here</body></message>`))
	alice.sm.id = "unknown-to-the-server"
	alice.sm.mu.Unlock()
	alice.Kill()
	for range alice.Events() {
	}

	next, err := Reconnect(ctx, alice, aliceAcc.pw, devtestTLSConfig(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { next.Close() })
	if next.Resumed() {
		t.Fatal("resumed a stream the server doesn't know")
	}
	unacked := next.Unacked()
	if len(unacked) != 1 || unacked[0].ID != "lost-1" || unacked[0].To != bobAcc.jid {
		t.Fatalf("Unacked() = %+v", unacked)
	}
	if err := next.Resend(unacked[0]); err != nil {
		t.Fatal(err)
	}

	timeout := time.After(5 * time.Second)
	for {
		select {
		case ev := <-bob.Events():
			if m, ok := ev.(MessageEvent); ok && m.ID == "lost-1" {
				if m.Body != "still here" {
					t.Errorf("body %q", m.Body)
				}
				return
			}
		case <-timeout:
			t.Fatal("bob never got the resent message")
		}
	}
}

// TestUnackedResentOnResume: a message the broken stream's server never
// acknowledged is sent again when the stream is resumed - before the new
// Client has its session, which nothing may touch yet - reaches its
// recipient, and its handling is acknowledged on the resumed stream.
func TestUnackedResentOnResume(t *testing.T) {
	aliceAcc := newAccount(t)
	bobAcc := newAccount(t)
	alice, bob := dialAliceBob(t, aliceAcc, bobAcc)
	ctx := context.Background()
	deadline := time.Now().Add(5 * time.Second)
	for !alice.Resumable() {
		if time.Now().After(deadline) {
			t.Fatal("alice's stream isn't resumable")
		}
		time.Sleep(20 * time.Millisecond)
	}
	alice.sm.mu.Lock()
	alice.sm.unacked = append(alice.sm.unacked, []byte(`<message to='`+bobAcc.jid+`' id='lost-2' type='chat'><body>again</body></message>`))
	alice.sm.mu.Unlock()
	alice.Kill()
	for range alice.Events() {
	}

	next, err := Reconnect(ctx, alice, aliceAcc.pw, devtestTLSConfig(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { next.Close() })
	if !next.Resumed() {
		t.Fatal("alice's stream wasn't resumed")
	}

	timeout := time.After(5 * time.Second)
	for got, handled := false, false; !got || !handled; {
		select {
		case ev := <-bob.Events():
			if m, ok := ev.(MessageEvent); ok && m.ID == "lost-2" {
				got = true
			}
		case ev := <-next.Events():
			if h, ok := ev.(MessagesHandledEvent); ok && slices.ContainsFunc(h.Messages, func(m SentMessage) bool { return m.ID == "lost-2" }) {
				handled = true
			}
		case <-timeout:
			t.Fatalf("bob got it: %v; alice's server acknowledged it: %v", got, handled)
		}
	}
}

// TestMessageHandledAgainstProsody: the server acknowledges a message we
// send as handled (XEP-0198 §4).
func TestMessageHandledAgainstProsody(t *testing.T) {
	aliceAcc := newAccount(t)
	bobAcc := newAccount(t)
	alice, _ := dialAliceBob(t, aliceAcc, bobAcc)
	deadline := time.Now().Add(5 * time.Second)
	for !alice.StreamManaged() {
		if time.Now().After(deadline) {
			t.Fatal("alice's stream isn't stream managed")
		}
		time.Sleep(20 * time.Millisecond)
	}
	id, err := alice.Send(context.Background(), bobAcc.jid, "counted", SendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	timeout := time.After(5 * time.Second)
	for {
		select {
		case ev := <-alice.Events():
			if h, ok := ev.(MessagesHandledEvent); ok && slices.ContainsFunc(h.Messages, func(m SentMessage) bool { return m.ID == id }) {
				return
			}
		case <-timeout:
			t.Fatal("the server never acknowledged handling the message")
		}
	}
}

// TestSettleAgainstProsody: before closing, what the server acknowledges
// is settled; a message it never got is reported once the wait is over.
func TestSettleAgainstProsody(t *testing.T) {
	aliceAcc := newAccount(t)
	bobAcc := newAccount(t)
	alice, _ := dialAliceBob(t, aliceAcc, bobAcc)
	ctx := context.Background()
	deadline := time.Now().Add(5 * time.Second)
	for !alice.StreamManaged() {
		if time.Now().After(deadline) {
			t.Fatal("alice's stream isn't stream managed")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := alice.Send(ctx, bobAcc.jid, "settled", SendOptions{}); err != nil {
		t.Fatal(err)
	}
	settleCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	left := alice.Settle(settleCtx)
	cancel()
	if len(left) != 0 {
		t.Fatalf("left unacknowledged: %+v", left)
	}

	// Counted as sent, never written: the server can't acknowledge it.
	alice.sm.mu.Lock()
	alice.sm.unacked = append(alice.sm.unacked, []byte(`<message to='`+bobAcc.jid+`' id='never' type='chat'/>`))
	alice.sm.mu.Unlock()
	settleCtx, cancel = context.WithTimeout(ctx, 500*time.Millisecond)
	left = alice.Settle(settleCtx)
	cancel()
	if len(left) != 1 || left[0].ID != "never" {
		t.Fatalf("left unacknowledged: %+v, want the one never sent", left)
	}
}
