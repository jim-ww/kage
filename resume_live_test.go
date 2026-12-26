//go:build integration

package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/xmpp"
)

// TestReconnectResumesBrokenStream: after a connection drops,
// reconnectWithBackoff resumes the stream (XEP-0198) rather than starting a
// new one.
func TestReconnectResumesBrokenStream(t *testing.T) {
	aliceAcc := newAccount(t)
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()

	client, err := xmpp.Dial(ctx, aliceAcc.jid, aliceAcc.pw, tlsConfig)
	if err != nil {
		t.Fatalf("dial alice: %v", err)
	}
	_, db, err := storage.Open(filepath.Join(t.TempDir(), "alice-resume.db"))
	if err != nil {
		t.Fatal(err)
	}
	s := &accountSession{
		account:   config.Account{JID: aliceAcc.jid, Password: aliceAcc.pw},
		db:        db,
		tlsConfig: tlsConfig,
	}
	s.client.Store(client)
	a := &adapter{sessions: []*accountSession{s}}

	deadline := time.Now().Add(5 * time.Second)
	for !client.Resumable() {
		if time.Now().After(deadline) {
			t.Fatal("alice's stream isn't resumable")
		}
		time.Sleep(20 * time.Millisecond)
	}
	client.Kill()
	for range client.Events() {
	}

	reconnectCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if !reconnectWithBackoff(reconnectCtx, reconnectCtx, a, s, client) {
		t.Fatal("the stream wasn't resumed")
	}
	resumed := s.client.Load()
	t.Cleanup(func() { resumed.Close() })
	if resumed == client || !resumed.Resumed() {
		t.Error("the session's client isn't the resumed stream")
	}
}
