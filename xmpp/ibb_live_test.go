//go:build integration

package xmpp

import (
	"bytes"
	"context"
	"crypto/rand"
	"testing"
	"time"
)

// TestIBBAgainstProsody: what alice sends bob over a bytestream arrives
// whole, through the server.
func TestIBBAgainstProsody(t *testing.T) {
	aliceAcc := newAccount(t)
	bobAcc := newAccount(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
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

	want := make([]byte, 100*IBBBlockSize+123)
	rand.Read(want)
	var got bytes.Buffer
	done := bob.AcceptIBB(alice.session.LocalAddr().String(), "ibb-live", IBBBlockSize, &got)
	var acked int64
	if err := alice.SendIBB(ctx, bob.session.LocalAddr().String(), "ibb-live", IBBBlockSize, bytes.NewReader(want), func(n int64) { acked = n }); err != nil {
		t.Fatalf("send: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("stream not closed")
	}
	if !bytes.Equal(got.Bytes(), want) {
		t.Errorf("got %d bytes, want the %d sent", got.Len(), len(want))
	}
	if acked != int64(len(want)) {
		t.Errorf("acknowledged %d, want %d", acked, len(want))
	}
}
