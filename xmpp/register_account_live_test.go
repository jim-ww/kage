//go:build integration

package xmpp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"testing"
)

// TestChangePasswordLive checks the new password logs in and the old one
// no longer does.
func TestChangePasswordLive(t *testing.T) {
	ctx := context.Background()
	tlsConfig := devtestTLSConfig(t)
	var b [8]byte
	_, _ = rand.Read(b[:])
	addr := "kagetest-" + hex.EncodeToString(b[:]) + "@localhost"
	if err := Register(ctx, addr, "old", tlsConfig, nil, nil); err != nil {
		t.Skipf("registering %s: %v", addr, err)
	}
	c, err := Dial(ctx, addr, "old", tlsConfig)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	if err := c.ChangePassword(ctx, "new", func() (string, error) { return "old", nil }); err != nil {
		t.Fatalf("changing: %v", err)
	}
	c.Close()
	if c, err := Dial(ctx, addr, "old", tlsConfig); err == nil {
		c.Close()
		t.Error("the old password still logs in")
	}
	c, err = Dial(ctx, addr, "new", tlsConfig)
	if err != nil {
		t.Fatalf("the new password: %v", err)
	}
	c.Close()
}

// TestCancelRegistrationLive checks the account is gone from the server:
// it no longer logs in.
func TestCancelRegistrationLive(t *testing.T) {
	ctx := context.Background()
	tlsConfig := devtestTLSConfig(t)
	var b [8]byte
	_, _ = rand.Read(b[:])
	addr := "kagetest-" + hex.EncodeToString(b[:]) + "@localhost"
	if err := Register(ctx, addr, "pw", tlsConfig, nil, nil); err != nil {
		t.Skipf("registering %s: %v", addr, err)
	}
	c, err := Dial(ctx, addr, "pw", tlsConfig)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	if err := c.CancelRegistration(ctx); err != nil {
		t.Fatalf("cancelling: %v", err)
	}
	if !c.Closed() {
		t.Error("the client isn't closed")
	}
	c.Close()
	if c, err := Dial(ctx, addr, "pw", tlsConfig); err == nil {
		c.Close()
		t.Error("the deleted account still logs in")
	}
}
