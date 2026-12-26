//go:build integration

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
)

// TestSentAroundADropLive: a message sent as the connection breaks, or while
// offline, to a contact or a room, is queued and arrives once reconnected, a
// room's after it has let us in again.
func TestSentAroundADropLive(t *testing.T) {
	tlsConfig := devtestTLSConfig(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	aliceA, alice := newRoomTestAccount(ctx, t, tlsConfig)
	bobA, bob := newRoomTestAccount(ctx, t, tlsConfig)
	setupOmemo(ctx, alice)
	setupOmemo(ctx, bob)

	var b [6]byte
	_, _ = rand.Read(b[:])
	room := "kagetest-" + hex.EncodeToString(b[:]) + "@conference.localhost"
	if err := aliceA.JoinRoom(0, room, "alice", ""); err != nil {
		t.Fatal(err)
	}
	if err := bobA.JoinRoom(0, room, "bob", ""); err != nil {
		t.Fatal(err)
	}

	dead := alice.client.Load()
	want, _ := alice.wantOnline(ctx)
	dead.Kill()
	<-dead.Done()
	sendQueued := func(text string) {
		t.Helper()
		for _, to := range []string{room, bob.account.JID} {
			if _, err := aliceA.send(ctx, 0, to, text, ui.SendOptions{}); !errors.Is(err, ui.ErrQueued) {
				t.Fatalf("sending to %s: %v, want it queued", to, err)
			}
		}
	}
	bobHas := func(n int, text string) {
		t.Helper()
		for _, peer := range []string{room, alice.account.JID} {
			eventually(t, 15*time.Second, "bob getting "+text+" from "+peer, func() bool {
				hist := loadHistory(ctx, bob, peer, peer)
				return len(hist) == n && hist[n-1].Content == text
			})
		}
	}
	reconnect := func(want context.Context, prev *xmpp.Client) {
		if !reconnectWithBackoff(ctx, want, aliceA, alice, prev) {
			go enterRooms(ctx, aliceA.srv, 0, alice)
		}
		listen(ctx, aliceA.srv, 0, alice)
	}
	alice.adapter.Store(aliceA)
	t.Cleanup(func() { alice.client.Load().Close() })

	sendQueued("over the gap")
	go reconnect(want, dead)
	bobHas(1, "over the gap")

	closed := alice.wantOffline()
	if closed == nil {
		t.Fatal("no client to close")
	} else if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	if reconnectWithBackoff(ctx, want, aliceA, alice, dead) {
		t.Error("reconnected an account taken offline")
	}
	if _, err := alice.liveClient(); err == nil {
		t.Error("online after being taken offline")
	}

	// Its stream can't be resumed: the room has to be entered again.
	sendQueued("while away")
	want, _ = alice.wantOnline(ctx)
	go reconnect(want, closed)
	bobHas(2, "while away")
}
