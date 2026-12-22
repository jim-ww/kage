//go:build integration

package xmpp

import (
	"context"
	"testing"
	"time"
)

// TestInvisibleSupportedNoError verifies InvisibleSupported completes a
// disco#info round trip against a real server without erroring, whatever the
// server's actual answer is - the caller-facing contract is "false and no
// hang" on an unsupporting server, not any particular boolean.
func TestInvisibleSupportedNoError(t *testing.T) {
	aliceAcc := newAccount(t)
	tlsConfig := devtestTLSConfig(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	alice, err := Dial(ctx, aliceAcc.jid, aliceAcc.pw, tlsConfig)
	if err != nil {
		t.Fatalf("dial alice: %v", err)
	}
	defer alice.Close()

	done := make(chan bool, 1)
	go func() { done <- alice.InvisibleSupported(ctx) }()

	select {
	case <-done:
	case <-time.After(8 * time.Second):
		t.Fatal("InvisibleSupported did not return in time")
	}
}

// TestInvisibleSupportedCaches verifies the second call reuses the cached
// result instead of issuing another disco#info round trip - same contract as
// xmpp.Client.uploadService's cache (see upload_test.go's spirit, though that
// file doesn't cover its cache directly). We can't observe the wire
// directly here, so this just checks both calls agree and complete quickly,
// which would fail if the cache were bypassed and the second call had to wait
// out a slow/timing-out disco query.
func TestInvisibleSupportedCaches(t *testing.T) {
	aliceAcc := newAccount(t)
	tlsConfig := devtestTLSConfig(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	alice, err := Dial(ctx, aliceAcc.jid, aliceAcc.pw, tlsConfig)
	if err != nil {
		t.Fatalf("dial alice: %v", err)
	}
	defer alice.Close()

	first := alice.InvisibleSupported(ctx)

	fastCtx, fastCancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer fastCancel()
	second := alice.InvisibleSupported(fastCtx)

	if first != second {
		t.Errorf("InvisibleSupported: first call = %v, cached call = %v, want equal", first, second)
	}
}

// TestInvisibleRoundTrip goes invisible and visible again on a server
// with XEP-0186.
func TestInvisibleRoundTrip(t *testing.T) {
	aliceAcc := newAccount(t)
	tlsConfig := devtestTLSConfig(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	alice, err := Dial(ctx, aliceAcc.jid, aliceAcc.pw, tlsConfig)
	if err != nil {
		t.Fatalf("dial alice: %v", err)
	}
	defer alice.Close()
	if !alice.InvisibleSupported(ctx) {
		t.Skip("server without XEP-0186")
	}
	if err := alice.SetInvisible(ctx, true); err != nil {
		t.Fatalf("SetInvisible: %v", err)
	}
	if err := alice.SetPresence(ctx, ""); err != nil {
		t.Fatalf("SetPresence after SetInvisible: %v", err)
	}
}
